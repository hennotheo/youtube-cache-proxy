package store

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
)

func openWithVideos(t *testing.T, videos ...DiscoveryVideo) *Store {
	t.Helper()
	ctx := context.Background()
	s, err := Open(ctx, filepath.Join(t.TempDir(), "cache.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if _, err = s.CreateSearch(ctx, SearchInput{Query: "test"}); err != nil {
		t.Fatal(err)
	}
	job, err := s.ClaimSearch(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.CompleteSearch(ctx, job.ID, videos); err != nil {
		t.Fatal(err)
	}
	return s
}

func nextPage(t *testing.T, s *Store, perDay int) string {
	t.Helper()
	video, err := s.StartPageRead(context.Background(), perDay)
	if errors.Is(err, ErrNotFound) {
		return ""
	}
	if err != nil {
		t.Fatal(err)
	}
	return video.VideoID
}

func TestPagesAreOpenedNewestFirstAndGivenUpAfterTwoTries(t *testing.T) {
	s := openWithVideos(t,
		DiscoveryVideo{VideoID: "older", PublishedAt: "2026-12-01T00:00:00Z", Partial: true}, DiscoveryVideo{VideoID: "newer", PublishedAt: "2026-12-02T00:00:00Z", Partial: true},
		DiscoveryVideo{VideoID: "complete", PublishedAt: "2026-12-03T00:00:00Z"}, DiscoveryVideo{VideoID: "live", PublishedAt: "2026-12-03T00:00:00Z", LiveStatus: "live", Partial: true})

	for _, expected := range []string{"newer", "older", "newer", "older", ""} {
		if got := nextPage(t, s, 50); got != expected {
			t.Fatalf("%q, want %q", got, expected)
		}
	}

	if err := s.ForgetPageRead(context.Background(), "older"); err != nil {
		t.Fatal(err)
	}
	if got := nextPage(t, s, 50); got != "older" {
		t.Fatalf("%q after a try taken back", got)
	}
}

func TestACompletedVideoIsNoLongerOpened(t *testing.T) {
	s := openWithVideos(t, DiscoveryVideo{VideoID: "video", Partial: true})
	if err := s.SaveDiscovery(context.Background(), DiscoveryVideo{VideoID: "video", Title: "Titre", PublishedAt: "2026-12-01T00:00:00Z"}); err != nil {
		t.Fatal(err)
	}
	found, err := s.FindDiscoveries(context.Background(), []string{"video"})
	if err != nil || found["video"].Title != "Titre" || nextPage(t, s, 50) != "" {
		t.Fatalf("%+v %v", found, err)
	}
}

func TestPagesRespectTheDailyLimitThePauseAndTheDownloads(t *testing.T) {
	ctx := context.Background()
	videos := []DiscoveryVideo{{VideoID: "a", Partial: true}, {VideoID: "b", Partial: true}}

	limited := openWithVideos(t, videos...)
	if nextPage(t, limited, 1) == "" || nextPage(t, limited, 1) != "" {
		t.Fatal("the daily limit is not kept")
	}

	downloaded := openWithVideos(t, videos...)
	source, err := downloaded.CreateSource(ctx, "aaaaaaaaaaa", "https://www.youtube.com/watch?v=aaaaaaaaaaa")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := downloaded.db.ExecContext(ctx, "INSERT INTO download_runs(id,requested_count,status,created_at) VALUES(1,1,'completed','2026-12-01T00:00:00Z')"); err != nil {
		t.Fatal(err)
	}
	if _, err := downloaded.db.ExecContext(ctx, `INSERT INTO download_attempts(run_id,source_id,video_id,attempt_number,status,started_at)
		VALUES(1,?,'aaaaaaaaaaa',1,'succeeded',strftime('%Y-%m-%dT%H:%M:%fZ','now'))`, source.ID); err != nil {
		t.Fatal(err)
	}
	if nextPage(t, downloaded, 1) != "" || nextPage(t, downloaded, 2) == "" {
		t.Fatal("the downloads of the day do not count")
	}

	s := openWithVideos(t, videos...)
	if err := s.SetPaused(ctx, true); err != nil {
		t.Fatal(err)
	}
	if nextPage(t, s, 50) != "" {
		t.Fatal("a page was opened during the pause")
	}
	if err := s.SetPaused(ctx, false); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, "INSERT INTO download_runs(requested_count,status,created_at) VALUES(1,'active','2026-12-01T00:00:00Z')"); err != nil {
		t.Fatal(err)
	}
	if nextPage(t, s, 50) != "" {
		t.Fatal("a page was opened during a batch of downloads")
	}
}
