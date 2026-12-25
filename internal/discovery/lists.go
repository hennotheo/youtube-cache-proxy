package discovery

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/hennotheo/youtube-cache-proxy/internal/pace"
	"github.com/hennotheo/youtube-cache-proxy/internal/store"
	"github.com/hennotheo/youtube-cache-proxy/internal/youtube"
)

const (
	// approximation is how far below the truth the date of a list may be rounded.
	approximation = 24 * time.Hour
	// maxListPause keeps a search under its time limit, whatever the pace of the downloads.
	maxListPause = 30 * time.Second
)

var channelID = regexp.MustCompile(`^UC[A-Za-z0-9_-]{22}$`)

// ListReader reads the public lists of YouTube.
type ListReader interface {
	ListVideos(ctx context.Context, address string, limit int) (youtube.Listing, error)
}

// Cache gives back the videos already known.
type Cache interface {
	FindDiscoveries(ctx context.Context, videoIDs []string) (map[string]store.DiscoveryVideo, error)
}

// Lists searches without an API key: it reads one or two public lists and opens no video.
// What a list does not say, PageReader completes later, at the pace of the downloads.
type Lists struct {
	reader ListReader
	cache  Cache
	pause  func(context.Context) error
}

// NewLists returns a provider that needs no key; pause is the wait between two lists.
func NewLists(reader ListReader, cache Cache, pause Pace) *Lists {
	return &Lists{reader: reader, cache: cache, pause: func(ctx context.Context) error {
		return pace.Wait(ctx, min(pause.next(), maxListPause))
	}}
}

// Search lists the videos of a playlist, of a channel or of a text search.
func (p *Lists) Search(ctx context.Context, in store.SearchInput) ([]store.DiscoveryVideo, error) {
	listed, err := p.list(ctx, in)
	if err != nil {
		return nil, publicError(err)
	}
	ids := make([]string, 0, len(listed))
	for _, video := range listed {
		ids = append(ids, video.VideoID)
	}
	known, err := p.cache.FindDiscoveries(ctx, ids)
	if err != nil {
		return nil, err
	}
	after, _ := time.Parse(time.RFC3339, in.PublishedAfter)
	before, _ := time.Parse(time.RFC3339, in.PublishedBefore)
	videos := make([]store.DiscoveryVideo, 0, len(listed))
	for _, video := range listed {
		since := after.Add(-approximation)
		if cached, found := known[video.VideoID]; found && !cached.Partial && cached.LiveStatus == "" {
			video, since = cached, after
		}
		if published(video, since, before) {
			videos = append(videos, video)
		}
	}
	return videos, nil
}

// list reads the pages that answer the request. A channel has two: its videos, and the recordings of its lives.
func (p *Lists) list(ctx context.Context, in store.SearchInput) ([]store.DiscoveryVideo, error) {
	if in.PlaylistID != "" {
		return p.read(ctx, "playlist?list="+url.QueryEscape(in.PlaylistID), maxListed, false)
	}
	if in.ChannelID == "" {
		return p.read(ctx, "results?search_query="+url.QueryEscape(in.Query)+"&sp="+periodFilter(in.PublishedAfter, time.Now()), pageSize, false)
	}
	channel, err := channelPath(in.ChannelID)
	if err != nil {
		return nil, err
	}
	if in.Query != "" {
		return p.read(ctx, channel+"/search?query="+url.QueryEscape(in.Query), pageSize, true)
	}
	recorded, err := p.read(ctx, channel+"/videos", maxListed, true)
	if err != nil && !errors.Is(err, youtube.ErrTabMissing) {
		return nil, err
	}
	if err := p.pause(ctx); err != nil {
		return nil, err
	}
	lives, err := p.read(ctx, channel+"/streams", maxListed, true)
	if err != nil && !errors.Is(err, youtube.ErrTabMissing) {
		return nil, err
	}
	return distinct(append(recorded, lives...)), nil
}

func (p *Lists) read(ctx context.Context, path string, limit int, ofChannel bool) ([]store.DiscoveryVideo, error) {
	listing, err := p.reader.ListVideos(ctx, "https://www.youtube.com/"+path, limit)
	if errors.Is(err, youtube.ErrRefused) {
		if err := p.pause(ctx); err != nil {
			return nil, err
		}
		listing, err = p.reader.ListVideos(ctx, "https://www.youtube.com/"+path, limit)
	}
	if err != nil {
		return nil, err
	}
	videos := make([]store.DiscoveryVideo, 0, len(listing.Videos))
	for _, listed := range listing.Videos {
		video := store.DiscoveryVideo{
			VideoID: listed.ID, Title: listed.Title, Description: listed.Description, ChannelID: listed.ChannelID, ChannelTitle: listed.Channel,
			Thumbnail: "https://i.ytimg.com/vi/" + listed.ID + "/mqdefault.jpg",
			Duration:  isoDuration(int64(listed.Duration)), LiveStatus: liveStatus(listed.LiveStatus), Partial: true,
		}
		if listed.Timestamp > 0 {
			video.PublishedAt = time.Unix(listed.Timestamp, 0).UTC().Format(time.RFC3339)
		}
		// The page of a channel does not repeat its name on each video.
		if ofChannel && video.ChannelID == "" {
			video.ChannelID, video.ChannelTitle = listing.ChannelID, listing.Channel
		}
		videos = append(videos, video)
	}
	return distinct(videos), nil
}

func channelPath(reference string) (string, error) {
	if name, isHandle := strings.CutPrefix(reference, "@"); isHandle && name != "" {
		return "@" + url.PathEscape(name), nil
	}
	if channelID.MatchString(reference) {
		return "channel/" + reference, nil
	}
	return "", youtube.ErrListingNotFound
}

// periodFilter is the smallest "upload date" filter of the results page that covers the period, among videos only.
func periodFilter(publishedAfter string, now time.Time) string {
	const week, month, year, always = "EgQIAxAB", "EgQIBBAB", "EgQIBRAB", "EgIQAQ=="
	after, err := time.Parse(time.RFC3339, publishedAfter)
	day := 24 * time.Hour
	switch age := now.Sub(after); {
	case err != nil || age > 365*day:
		return url.QueryEscape(always)
	case age <= 7*day:
		return week
	case age <= 28*day:
		return month
	default:
		return year
	}
}

// published keeps a video without a date: nothing says that it is out of the period.
func published(video store.DiscoveryVideo, after, before time.Time) bool {
	at, err := time.Parse(time.RFC3339, video.PublishedAt)
	return err != nil || !at.Before(after) && (before.IsZero() || at.Before(before))
}

func liveStatus(status string) string {
	switch status {
	case "is_live", "post_live": // The recording of a live that just ended is not ready yet.
		return "live"
	case "is_upcoming":
		return "upcoming"
	}
	return ""
}

func isoDuration(seconds int64) string {
	if seconds <= 0 {
		return ""
	}
	return fmt.Sprintf("PT%dS", seconds)
}

func distinct(videos []store.DiscoveryVideo) []store.DiscoveryVideo {
	seen := map[string]bool{}
	kept := make([]store.DiscoveryVideo, 0, len(videos))
	for _, video := range videos {
		if !seen[video.VideoID] {
			seen[video.VideoID] = true
			kept = append(kept, video)
		}
	}
	return kept
}

func publicError(err error) error {
	switch {
	case errors.Is(err, youtube.ErrListingNotFound):
		return &Error{Code: codeNotFound, Message: "youtube channel or playlist not found"}
	case youtube.IsBlocked(err):
		return &Error{Code: codeBlocked, Message: "youtube blocks the address of this server"}
	case errors.Is(err, youtube.ErrRefused):
		return &Error{Code: codeRefused, Message: "youtube refused this list twice"}
	}
	log.Printf("discovery: %v", err)
	return &Error{Code: codeUnavailable, Message: "youtube pages could not be read"}
}
