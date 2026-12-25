package youtube

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"slices"
	"testing"
)

func TestListVideosReadsAFlatPlaylist(t *testing.T) {
	var args []string
	d := &Downloader{executable: "fake-yt-dlp", commandContext: func(ctx context.Context, _ string, given ...string) *exec.Cmd {
		args = given
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=TestListingHelper")
		cmd.Env = append(os.Environ(), "LISTING_HELPER=1")
		return cmd
	}}

	listing, err := d.ListVideos(context.Background(), "https://www.youtube.com/@chaine/videos", 200)

	if err != nil || listing.Channel != "Chaîne" || listing.ChannelID != "UC1" || len(listing.Videos) != 2 {
		t.Fatalf("%+v %v", listing, err)
	}
	if first := listing.Videos[0]; first.ID != "aaaaaaaaaaa" || first.Duration != 3725 || first.Timestamp != 1796428800 {
		t.Fatalf("%+v", first)
	}
	if second := listing.Videos[1]; second.Duration != 0 || second.Timestamp != 0 || second.LiveStatus != "is_upcoming" {
		t.Fatalf("%+v", second)
	}
	for _, expected := range []string{"--flat-playlist", "--ignore-config", "--no-cookies", "200"} {
		if !slices.Contains(args, expected) {
			t.Fatalf("missing %s in %v", expected, args)
		}
	}
}

func TestListingHelper(t *testing.T) {
	if os.Getenv("LISTING_HELPER") != "1" {
		return
	}
	// The shape given by yt-dlp 2026.10.26; a list may also hold a playlist, which is not a video.
	_, _ = os.Stdout.WriteString(`{"channel":"Chaîne","channel_id":"UC1","entries":[
		{"id":"aaaaaaaaaaa","title":"Un","duration":3725,"timestamp":1796428800,"live_status":null,"channel":null},
		{"id":"PLxxxxxxxxxxxxxxxx","title":"Une playlist"},
		{"id":"bbbbbbbbbbb","title":"Deux","duration":null,"timestamp":null,"live_status":"is_upcoming"}]}`)
	os.Exit(0)
}

func TestListVideosOnlyOpensYouTube(t *testing.T) {
	d := &Downloader{commandContext: func(context.Context, string, ...string) *exec.Cmd {
		t.Fatal("yt-dlp was started")
		return nil
	}}
	for _, address := range []string{"", "--exec=x", "https://example.com/"} {
		if _, err := d.ListVideos(context.Background(), address, 10); err == nil {
			t.Fatalf("%q was accepted", address)
		}
	}
}

func TestListingFailures(t *testing.T) {
	for _, test := range []struct {
		name, stderr string
		expected     error
	}{
		{"unknown channel", "ERROR: [youtube:tab] UCx: YouTube said: This channel does not exist.", ErrListingNotFound},
		{"unknown handle", "ERROR: [youtube:tab] @x/videos: Unable to download API page: HTTP Error 404: Not Found", ErrListingNotFound},
		{"unknown playlist", "ERROR: [youtube:tab] PLx: Unable to download API page: HTTP Error 400: Bad Request", ErrListingNotFound},
		{"no live", "ERROR: [youtube:tab] @x: This channel does not have a streams tab", ErrTabMissing},
		{"robot check", "ERROR: [youtube] abc: Sign in to confirm you’re not a bot. Use --cookies", ErrBlocked},
		{"too many requests", "ERROR: [youtube:tab] x: HTTP Error 429: Too Many Requests", ErrBlocked},
		{"passing refusal", "ERROR: query \"x\" page 1: Unable to download API page: HTTP Error 403: Forbidden", ErrRefused},
		{"warning of a retry", "WARNING: [youtube:tab] HTTP Error 429: Too Many Requests. Retrying\nERROR: [youtube:tab] @x: This channel does not have a streams tab", ErrTabMissing},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, err := newErrorTestDownloader(test.stderr).ListVideos(context.Background(), "https://www.youtube.com/@x/videos", 10)
			if !errors.Is(err, test.expected) {
				t.Fatalf("%v, want %v", err, test.expected)
			}
		})
	}
}

func TestIsBlockedTellsTheAddressFromTheVideo(t *testing.T) {
	_, blocked := newErrorTestDownloader("ERROR: [youtube] abc: Sign in to confirm you’re not a bot.").FetchMetadata(context.Background(), "abc123def45")
	_, private := newErrorTestDownloader("ERROR: [youtube] abc: Private video. Sign in if you've been granted access").FetchMetadata(context.Background(), "abc123def45")
	if !IsBlocked(blocked) || IsBlocked(private) || IsBlocked(nil) {
		t.Fatal(blocked, private)
	}
}
