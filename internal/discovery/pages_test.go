package discovery

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/hennotheo/youtube-cache-proxy/internal/store"
	"github.com/hennotheo/youtube-cache-proxy/internal/youtube"
)

// fakePages is a cache that holds one video to complete.
type fakePages struct {
	next      error
	details   youtube.VideoMetadata
	refusal   error
	saved     store.DiscoveryVideo
	forgotten string
	perDay    int
}

func (f *fakePages) StartPageRead(_ context.Context, perDay int) (store.DiscoveryVideo, error) {
	f.perDay = perDay
	return store.DiscoveryVideo{VideoID: "video", Title: "Translated", Duration: "PT600S", PublishedAt: "2026-12-10T12:00:00Z", ChannelTitle: "Chaîne", Partial: true}, f.next
}

func (f *fakePages) ForgetPageRead(_ context.Context, id string) error {
	f.forgotten = id
	return nil
}

func (f *fakePages) SaveDiscovery(_ context.Context, video store.DiscoveryVideo) error {
	f.saved = video
	return nil
}

func (f *fakePages) FetchMetadata(context.Context, string) (youtube.VideoMetadata, error) {
	return f.details, f.refusal
}

func TestAPageCompletesWhatTheListSaid(t *testing.T) {
	f := &fakePages{details: youtube.VideoMetadata{Title: "Titre", Description: "Texte", ChannelID: "UC1", DurationSeconds: 601, PublishedAt: "2026-12-09"}}

	wait := NewPageReader(f, f, Pace{Min: 10 * time.Second, Max: 30 * time.Second, PerDay: 50}).readNext(context.Background())

	expected := store.DiscoveryVideo{VideoID: "video", Title: "Titre", Description: "Texte", ChannelID: "UC1", ChannelTitle: "Chaîne", Duration: "PT601S", PublishedAt: "2026-12-09T00:00:00Z"}
	if f.saved != expected || f.perDay != 50 {
		t.Fatalf("%+v, %d per day", f.saved, f.perDay)
	}
	if wait < 10*time.Second || wait > 30*time.Second {
		t.Fatalf("waits %v", wait)
	}
}

func TestTheReaderStepsBackWhenThereIsNothingToOpenOrWhenBlocked(t *testing.T) {
	for _, test := range []struct {
		name      string
		pages     fakePages
		wait      span
		forgotten string
	}{
		{"nothing to open now", fakePages{next: store.ErrNotFound}, span{idlePause, idlePause}, ""},
		{"robot check", fakePages{refusal: youtube.ErrBlocked}, blockedBreak, "video"},
		{"page that does not open", fakePages{refusal: errors.New("members only")}, span{10 * time.Second, 10 * time.Second}, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := test.pages
			wait := NewPageReader(&f, &f, Pace{Min: 10 * time.Second, Max: 10 * time.Second}).readNext(context.Background())
			if wait < test.wait.min || wait > test.wait.max || f.saved.VideoID != "" || f.forgotten != test.forgotten {
				t.Fatalf("waits %v, saved %+v, forgot %q", wait, f.saved, f.forgotten)
			}
		})
	}
}
