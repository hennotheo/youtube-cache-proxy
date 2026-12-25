package discovery

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hennotheo/youtube-cache-proxy/internal/store"
	"github.com/hennotheo/youtube-cache-proxy/internal/youtube"
)

const site = "https://www.youtube.com/"

// fakeYouTube answers by address; an unknown page has no such tab.
type fakeYouTube struct {
	listings map[string]youtube.Listing
	refusal  error
	refusals int
	cached   map[string]store.DiscoveryVideo
	steps    []string
}

func (f *fakeYouTube) ListVideos(_ context.Context, address string, _ int) (youtube.Listing, error) {
	f.steps = append(f.steps, strings.TrimPrefix(address, site))
	if f.refusal != nil {
		return youtube.Listing{}, f.refusal
	}
	if f.refusals > 0 {
		f.refusals--
		return youtube.Listing{}, youtube.ErrRefused
	}
	listing, found := f.listings[strings.TrimPrefix(address, site)]
	if !found {
		return youtube.Listing{}, youtube.ErrTabMissing
	}
	return listing, nil
}

func (f *fakeYouTube) FindDiscoveries(context.Context, []string) (map[string]store.DiscoveryVideo, error) {
	return f.cached, nil
}

func (f *fakeYouTube) lists() *Lists {
	lists := NewLists(f, f, Pace{})
	lists.pause = func(context.Context) error { f.steps = append(f.steps, "pause"); return nil }
	return lists
}

func (f *fakeYouTube) search(t *testing.T, in store.SearchInput) []store.DiscoveryVideo {
	t.Helper()
	videos, err := f.lists().Search(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	return videos
}

func on(day int) int64 { return time.Date(2026, 12, day, 12, 0, 0, 0, time.UTC).Unix() }

func idsOf(videos []store.DiscoveryVideo) string {
	ids := make([]string, 0, len(videos))
	for _, video := range videos {
		ids = append(ids, video.VideoID)
	}
	return strings.Join(ids, " ")
}

func TestAChannelGivesItsVideosAndItsLives(t *testing.T) {
	f := &fakeYouTube{listings: map[string]youtube.Listing{
		"@chaine/videos":  {Channel: "Chaîne", ChannelID: "UC1", Videos: []youtube.ListedVideo{{ID: "video", Title: "Titre", Duration: 600, Timestamp: on(10)}}},
		"@chaine/streams": {Channel: "Chaîne", ChannelID: "UC1", Videos: []youtube.ListedVideo{{ID: "live", LiveStatus: "is_live"}, {ID: "video"}, {ID: "soon", LiveStatus: "is_upcoming"}}},
	}}

	videos := f.search(t, store.SearchInput{ChannelID: "@chaine", PublishedAfter: "2026-12-01T00:00:00Z"})

	if idsOf(videos) != "video live soon" || videos[1].LiveStatus != "live" || videos[2].LiveStatus != "upcoming" {
		t.Fatalf("%+v", videos)
	}
	expected := store.DiscoveryVideo{VideoID: "video", Title: "Titre", ChannelID: "UC1", ChannelTitle: "Chaîne", PublishedAt: "2026-12-10T12:00:00Z",
		Thumbnail: "https://i.ytimg.com/vi/video/mqdefault.jpg", Duration: "PT600S", Partial: true}
	if videos[0] != expected {
		t.Fatalf("%+v", videos[0])
	}
}

func TestTheCacheIsPreferredToTheListAndThePeriodIsKept(t *testing.T) {
	f := &fakeYouTube{
		listings: map[string]youtube.Listing{"playlist?list=PL1": {Channel: "Auteur", Videos: []youtube.ListedVideo{
			{ID: "old", Timestamp: on(1)}, {ID: "known", Timestamp: on(20)}, {ID: "knownold", Timestamp: on(20)}, {ID: "waslive", Title: "Rediffusion", Timestamp: on(20)}, {ID: "rounded", Timestamp: on(9)}, {ID: "undated"},
		}}},
		cached: map[string]store.DiscoveryVideo{
			"known": {VideoID: "known", Title: "En cache", PublishedAt: "2026-12-20T08:00:00Z"}, "knownold": {VideoID: "knownold", PublishedAt: "2026-11-20T08:00:00Z"},
			"waslive": {VideoID: "waslive", LiveStatus: "live"},
		},
	}

	videos := f.search(t, store.SearchInput{PlaylistID: "PL1", PublishedAfter: "2026-12-10T00:00:00Z"})

	if idsOf(videos) != "known waslive rounded undated" || videos[0].Title != "En cache" || videos[1].Title != "Rediffusion" {
		t.Fatalf("%+v", videos)
	}
	if videos[1].ChannelTitle != "" {
		t.Fatal("the author of a playlist is not the one of its videos")
	}
}

func TestEachRequestReadsItsPages(t *testing.T) {
	id := "UC" + strings.Repeat("a", 22)
	for _, test := range []struct {
		in       store.SearchInput
		expected []string
	}{
		{store.SearchInput{Query: "énergie & climat"}, []string{"results?search_query=%C3%A9nergie+%26+climat&sp=EgIQAQ%3D%3D"}},
		{store.SearchInput{Query: "budget", ChannelID: "@a/b?c"}, []string{"@a%2Fb%3Fc/search?query=budget"}},
		{store.SearchInput{ChannelID: id}, []string{"channel/" + id + "/videos", "pause", "channel/" + id + "/streams"}},
		{store.SearchInput{PlaylistID: "PL1"}, []string{"playlist?list=PL1"}},
	} {
		f := &fakeYouTube{listings: map[string]youtube.Listing{}}
		_, _ = f.lists().Search(context.Background(), test.in)
		if !slices.Equal(f.steps, test.expected) {
			t.Fatalf("%+v read %v", test.in, f.steps)
		}
	}
}

func TestThePeriodChoosesTheFilterOfTheResults(t *testing.T) {
	now := time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC)
	for after, expected := range map[string]string{
		"2026-12-20T00:00:00Z": "EgQIAxAB", "2026-12-11T00:00:00Z": "EgQIBBAB", "2026-09-26T00:00:00Z": "EgQIBRAB", "2020-01-01T00:00:00Z": "EgIQAQ%3D%3D", "": "EgIQAQ%3D%3D",
	} {
		if got := periodFilter(after, now); got != expected {
			t.Fatalf("%s: %s", after, got)
		}
	}
}

func TestRefusalsHaveAStableCode(t *testing.T) {
	for _, test := range []struct {
		channel string
		refusal error
		code    string
	}{
		{"@x", youtube.ErrListingNotFound, codeNotFound}, {"not-a-channel", nil, codeNotFound}, {"@x", youtube.ErrBlocked, codeBlocked}, {"@x", errors.New("secret detail"), codeUnavailable},
	} {
		f := &fakeYouTube{refusal: test.refusal}
		_, err := f.lists().Search(context.Background(), store.SearchInput{ChannelID: test.channel})
		var public *Error
		if !errors.As(err, &public) || public.Code != test.code || strings.Contains(public.Message, "secret") {
			t.Fatalf("%v: %v", test.refusal, err)
		}
	}
}

func TestAPassingRefusalIsTriedOnceMoreAndASecondOneFailsThisSearchOnly(t *testing.T) {
	f := &fakeYouTube{refusals: 1, listings: map[string]youtube.Listing{"playlist?list=PL1": {Videos: []youtube.ListedVideo{{ID: "video"}}}}}
	if videos := f.search(t, store.SearchInput{PlaylistID: "PL1"}); idsOf(videos) != "video" || strings.Join(f.steps, " ") != "playlist?list=PL1 pause playlist?list=PL1" {
		t.Fatalf("%+v after %v", videos, f.steps)
	}

	f.refusals = 2
	if _, err := f.lists().Search(context.Background(), store.SearchInput{PlaylistID: "PL1"}); err == nil || failureCode(err) != codeRefused {
		t.Fatalf("%v", err)
	}
}
