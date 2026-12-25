package youtube

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"
)

var (
	// ErrListingNotFound indicates a channel or a playlist that YouTube does not know or does not show.
	ErrListingNotFound = errors.New("youtube listing not found")
	// ErrTabMissing indicates a channel without this kind of videos.
	ErrTabMissing = errors.New("youtube channel has no such tab")
	// ErrBlocked indicates that YouTube asks this address to prove it is not a robot, or to slow down.
	ErrBlocked = errors.New("youtube blocks this address")
	// ErrRefused is a refusal of this list only, mostly of a text search: the others still pass, and this one may later.
	ErrRefused = errors.New("youtube refused the list")
)

// ListedVideo is what a list of YouTube says of a video, without opening its page.
type ListedVideo struct {
	ID          string  `json:"id"`
	Title       string  `json:"title"`
	Description string  `json:"description"`
	Channel     string  `json:"channel"`
	ChannelID   string  `json:"channel_id"`
	Duration    float64 `json:"duration"`
	// Timestamp is approximate: YouTube only writes "3 weeks ago". Zero when unknown.
	Timestamp  int64  `json:"timestamp"`
	LiveStatus string `json:"live_status"`
}

// Listing is one page of YouTube that lists videos; its channel is the one that the page belongs to.
type Listing struct {
	Channel   string        `json:"channel"`
	ChannelID string        `json:"channel_id"`
	Videos    []ListedVideo `json:"entries"`
}

// ListVideos reads the first videos of a channel tab, a playlist or a results page, in one short yt-dlp run.
func (d *Downloader) ListVideos(ctx context.Context, address string, limit int) (Listing, error) {
	args, err := buildListingArgs(address, limit)
	if err != nil {
		return Listing{}, err
	}
	cmd := d.commandContext(ctx, d.executable, args...)
	cmd.Stdin = nil
	output, err := cmd.Output()
	if err != nil {
		if ctx.Err() != nil {
			return Listing{}, ctx.Err()
		}
		var stderr string
		var exitError *exec.ExitError
		if errors.As(err, &exitError) {
			stderr = string(exitError.Stderr)
		}
		return Listing{}, classifyListingFailure(stderr, err)
	}
	var listing Listing
	if err := json.Unmarshal(output, &listing); err != nil {
		return Listing{}, fmt.Errorf("decode yt-dlp listing: %w", err)
	}
	videos := listing.Videos[:0]
	for _, video := range listing.Videos {
		if videoIDPattern.MatchString(video.ID) {
			videos = append(videos, video)
		}
	}
	listing.Videos = videos
	return listing, nil
}

func buildListingArgs(address string, limit int) ([]string, error) {
	if !strings.HasPrefix(address, "https://www.youtube.com/") || limit < 1 {
		return nil, fmt.Errorf("a YouTube address and a limit are required")
	}
	return []string{
		"--ignore-config",
		"--no-cookies",
		"--no-cookies-from-browser",
		"--flat-playlist",
		"--playlist-end", fmt.Sprint(limit),
		"--extractor-args", "youtubetab:approximate_date",
		"--dump-single-json",
		address,
	}, nil
}

func classifyListingFailure(stderr string, cause error) error {
	message := errorLines(stderr)
	switch {
	case isBlocked(message):
		return ErrBlocked
	case strings.Contains(message, "HTTP Error 403"):
		return ErrRefused
	case strings.Contains(message, "does not have a"):
		return ErrTabMissing
	case strings.Contains(message, "does not exist"), strings.Contains(message, "HTTP Error 404"), strings.Contains(message, "HTTP Error 400"):
		return ErrListingNotFound
	}
	return fmt.Errorf("read yt-dlp listing: %w", classifyYTDLPFailure(stderr, cause))
}

// IsBlocked reports whether YouTube refused because of this address, not because of the video.
func IsBlocked(err error) bool {
	if errors.Is(err, ErrBlocked) {
		return true
	}
	var failure *ytDLPFailure
	return errors.As(err, &failure) && isBlocked(errorLines(failure.message))
}

func isBlocked(message string) bool {
	return strings.Contains(message, "not a bot") || strings.Contains(message, "HTTP Error 429")
}

// errorLines leaves the warnings out: those of the retries carry the same HTTP codes as a failure.
func errorLines(stderr string) string {
	var kept []string
	for _, line := range strings.Split(stderr, "\n") {
		if strings.HasPrefix(line, "ERROR:") {
			kept = append(kept, line)
		}
	}
	return strings.Join(kept, "\n")
}
