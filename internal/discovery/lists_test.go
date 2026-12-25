package discovery

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hennotheo/youtube-cache-proxy/internal/store"
	"github.com/hennotheo/youtube-cache-proxy/internal/youtube"
)

const site = "https://www.youtube.com/"

// fakeYouTube answers by address and by video; an unknown page has no such tab.
type fakeYouTube struct {
	listings map[string]youtube.Listing
	refusal  error
	pages    map[string]youtube.VideoMetadata
	refused  map[string]error
	cached   map[string]store.DiscoveryVideo
	read     []string
	opened   []string
}

func (f *fakeYouTube) ListVideos(_ context.Context, address string, _ int) (youtube.Listing, error) {
	f.read = append(f.read, strings.TrimPrefix(address, site))
	if f.refusal != nil {
		return youtube.Listing{}, f.refusal
	}
	listing, found := f.listings[strings.TrimPrefix(address, site)]
	if !found {
		return youtube.Listing{}, youtube.ErrTabMissing
	}
	return listing, nil
}

func (f *fakeYouTube) FetchMetadata(_ context.Context, id string) (youtube.VideoMetadata, error) {
	f.opened = append(f.opened, id)
	return f.pages[id], f.refused[id]
}

func (f *fakeYouTube) FindDiscoveries(context.Context, []string) (map[string]store.DiscoveryVideo, error) {
	return f.cached, nil
}

func (f *fakeYouTube) search(t *testing.T, in store.SearchInput) []store.DiscoveryVideo {
	t.Helper()
	pages := NewPages(f, f)
	pages.wait = func(context.Context) error { return nil }
	videos, err := pages.Search(context.Background(), in)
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

func TestAChannelGivesItsVideosAndItsLivesWithTheirDetails(t *testing.T) {
	f := &fakeYouTube{
		listings: map[string]youtube.Listing{
			"@chaine/videos":  {Channel: "Chaîne", ChannelID: "UC1", Videos: []youtube.ListedVideo{{ID: "video", Title: "Translated", Duration: 600, Timestamp: on(10)}}},
			"@chaine/streams": {Channel: "Chaîne", ChannelID: "UC1", Videos: []youtube.ListedVideo{{ID: "live", Title: "Direct", LiveStatus: "is_live"}, {ID: "replay", Title: "Rediffusion", Timestamp: on(12)}}},
		},
		pages: map[string]youtube.VideoMetadata{
			"video": {Title: "Titre", Description: "Texte", ChannelID: "UC1", ChannelName: "Chaîne", DurationSeconds: 601, PublishedAt: "2026-12-10"},
		},
		refused: map[string]error{"replay": errors.New("members only")},
	}

	videos := f.search(t, store.SearchInput{ChannelID: "@chaine", PublishedAfter: "2026-12-01T00:00:00Z"})

	if idsOf(videos) != "replay video live" || strings.Join(f.opened, " ") != "replay video" {
		t.Fatalf("%s, opened %v", idsOf(videos), f.opened)
	}
	expected := store.DiscoveryVideo{VideoID: "video", Title: "Titre", Description: "Texte", ChannelID: "UC1", ChannelTitle: "Chaîne",
		PublishedAt: "2026-12-10T00:00:00Z", Thumbnail: "https://i.ytimg.com/vi/video/mqdefault.jpg", Duration: "PT601S"}
	if videos[1] != expected {
		t.Fatalf("%+v", videos[1])
	}
	// A page that does not open leaves what the list says, and is marked for it.
	if replay := videos[0]; !replay.Partial || replay.Title != "Rediffusion" || replay.ChannelTitle != "Chaîne" || replay.PublishedAt != "2026-12-12T12:00:00Z" {
		t.Fatalf("%+v", replay)
	}
	if videos[2].LiveStatus != "live" {
		t.Fatalf("%+v", videos[2])
	}
}

func TestOnlyTheNewVideosOfThePeriodAreOpened(t *testing.T) {
	f := &fakeYouTube{
		listings: map[string]youtube.Listing{"playlist?list=PL1": {Channel: "Auteur", Videos: []youtube.ListedVideo{
			{ID: "old", Timestamp: on(1)}, {ID: "known", Timestamp: on(20)}, {ID: "waslive", Timestamp: on(20)}, {ID: "listed", Timestamp: on(20)}, {ID: "rounded", Timestamp: on(9)}, {ID: "undated"},
		}}},
		cached: map[string]store.DiscoveryVideo{
			"known": {VideoID: "known", Title: "En cache", PublishedAt: "2026-12-20T08:00:00Z"}, "waslive": {VideoID: "waslive", LiveStatus: "live"},
			"listed": {VideoID: "listed", Partial: true},
		},
		pages: map[string]youtube.VideoMetadata{"rounded": {PublishedAt: "2026-12-10"}, "undated": {PublishedAt: "2020-01-01"}},
	}

	videos := f.search(t, store.SearchInput{PlaylistID: "PL1", PublishedAfter: "2026-12-10T00:00:00Z"})

	if idsOf(videos) != "known waslive listed rounded" || videos[0].Title != "En cache" {
		t.Fatalf("%+v", videos)
	}
	if strings.Join(f.opened, " ") != "waslive listed rounded undated" {
		t.Fatal(f.opened)
	}
	if videos[1].ChannelTitle != "" {
		t.Fatal("the author of a playlist is not the one of its videos")
	}
}

func TestABlockedAddressStopsOpeningAndKeepsTheList(t *testing.T) {
	f := &fakeYouTube{
		listings: map[string]youtube.Listing{"@x/videos": {Videos: []youtube.ListedVideo{{ID: "a", Timestamp: on(3)}, {ID: "b", Timestamp: on(2)}, {ID: "c", Timestamp: on(1)}}}},
		refused:  map[string]error{"b": youtube.ErrBlocked},
	}

	videos := f.search(t, store.SearchInput{ChannelID: "@x"})

	if idsOf(videos) != "a b c" || strings.Join(f.opened, " ") != "a b" || videos[0].Partial || !videos[1].Partial || !videos[2].Partial {
		t.Fatalf("%+v, opened %v", videos, f.opened)
	}
}

func TestOneSearchOpensABoundedNumberOfPages(t *testing.T) {
	var many []youtube.ListedVideo
	for i := range 50 {
		many = append(many, youtube.ListedVideo{ID: fmt.Sprint(i), Timestamp: on(1) + int64(i)})
	}
	f := &fakeYouTube{listings: map[string]youtube.Listing{"@x/videos": {Videos: many}}}

	if videos := f.search(t, store.SearchInput{ChannelID: "@x"}); len(videos) != 50 || len(f.opened) != maxOpened || f.opened[0] != "49" {
		t.Fatalf("%d videos, opened %v", len(videos), f.opened)
	}
}

func TestTheMostRelevantResultsAreOpenedFirst(t *testing.T) {
	f := &fakeYouTube{listings: map[string]youtube.Listing{"results?search_query=budget&sp=EgIQAQ%3D%3D": {Videos: []youtube.ListedVideo{{ID: "relevant", Timestamp: on(1)}, {ID: "recent", Timestamp: on(9)}}}}}

	f.search(t, store.SearchInput{Query: "budget"})

	if strings.Join(f.opened, " ") != "relevant recent" {
		t.Fatal(f.opened)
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
		{store.SearchInput{ChannelID: id}, []string{"channel/" + id + "/videos", "channel/" + id + "/streams"}},
		{store.SearchInput{PlaylistID: "PL1"}, []string{"playlist?list=PL1"}},
	} {
		f := &fakeYouTube{listings: map[string]youtube.Listing{}}
		_, _ = NewPages(f, f).Search(context.Background(), test.in)
		if !slices.Equal(f.read, test.expected) {
			t.Fatalf("%+v read %v", test.in, f.read)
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
		_, err := NewPages(f, f).Search(context.Background(), store.SearchInput{ChannelID: test.channel})
		var public *Error
		if !errors.As(err, &public) || public.Code != test.code || strings.Contains(public.Message, "secret") {
			t.Fatalf("%v: %v", test.refusal, err)
		}
	}
}
