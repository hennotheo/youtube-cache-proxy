package discovery

import (
	"cmp"
	"context"
	"errors"
	"log"
	"time"

	"github.com/hennotheo/youtube-cache-proxy/internal/pace"
	"github.com/hennotheo/youtube-cache-proxy/internal/store"
	"github.com/hennotheo/youtube-cache-proxy/internal/youtube"
)

// idlePause separates two looks at the cache when there is no page to open, or not now.
const idlePause = 10 * time.Minute

// blockedBreak leaves YouTube alone once it asked for a proof that this is not a robot.
var blockedBreak = span{6 * time.Hour, 9 * time.Hour}

// Pace is the random pause that the service leaves between two accesses to YouTube, and their number in a day.
type Pace struct {
	Min, Max time.Duration
	PerDay   int
}

func (p Pace) next() time.Duration { return pace.Random(p.Min, p.Max) }

// VideoReader opens the page of a video.
type VideoReader interface {
	FetchMetadata(ctx context.Context, videoID string) (youtube.VideoMetadata, error)
}

// PageStore keeps the videos that only a list described.
type PageStore interface {
	StartPageRead(ctx context.Context, maxPer24Hours int) (store.DiscoveryVideo, error)
	ForgetPageRead(ctx context.Context, videoID string) error
	SaveDiscovery(ctx context.Context, video store.DiscoveryVideo) error
}

// PageReader completes the videos found in lists, one page at a time, in series and breaks.
type PageReader struct {
	reader VideoReader
	store  PageStore
	rhythm *Rhythm
}

// NewPageReader returns a reader that keeps to this pace.
func NewPageReader(reader VideoReader, pages PageStore, pause Pace) *PageReader {
	return &PageReader{reader: reader, store: pages, rhythm: NewRhythm(pause)}
}

// readNext opens one page at most and says how long to wait before the next.
func (p *PageReader) readNext(ctx context.Context) time.Duration {
	video, err := p.store.StartPageRead(ctx, p.rhythm.pace.PerDay)
	if err != nil {
		if !errors.Is(err, store.ErrNotFound) && ctx.Err() == nil {
			log.Printf("discovery: next page: %v", err)
		}
		return idlePause
	}
	details, err := p.reader.FetchMetadata(ctx, video.VideoID)
	if youtube.IsBlocked(err) {
		pause := blockedBreak.draw()
		log.Printf("discovery: YouTube blocks this address, no page is opened for %v", pause)
		if err := p.store.ForgetPageRead(ctx, video.VideoID); err != nil && ctx.Err() == nil {
			log.Printf("discovery: forget the read of %s: %v", video.VideoID, err)
		}
		return pause
	}
	if err != nil {
		if ctx.Err() == nil {
			log.Printf("discovery: page of %s: %v", video.VideoID, err)
		}
		return p.rhythm.next()
	}
	if err := p.store.SaveDiscovery(ctx, complete(video, details)); err != nil && ctx.Err() == nil {
		log.Printf("discovery: save %s: %v", video.VideoID, err)
	}
	return p.rhythm.next()
}

// complete prefers the page of the video: its date is exact, and its title is not translated.
func complete(video store.DiscoveryVideo, details youtube.VideoMetadata) store.DiscoveryVideo {
	video.Partial = false
	video.Title = cmp.Or(details.Title, video.Title)
	video.Description = details.Description
	video.ChannelID = cmp.Or(details.ChannelID, video.ChannelID)
	video.ChannelTitle = cmp.Or(details.ChannelName, video.ChannelTitle)
	video.LiveStatus = liveStatus(details.LiveStatus)
	if details.DurationSeconds > 0 {
		video.Duration = isoDuration(details.DurationSeconds)
	}
	if details.PublishedAt != "" {
		video.PublishedAt = details.PublishedAt + "T00:00:00Z"
	}
	return video
}
