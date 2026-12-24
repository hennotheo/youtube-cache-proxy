// Package discovery provides metadata-only YouTube discovery, independent of downloads.
package discovery

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/hennotheo/youtube-cache-proxy/internal/store"
)

const (
	pageSize = 50
	// maxListed bounds what one search reads of a channel or a playlist.
	maxListed = 200
	// maxPages bounds the quota one search spends: a playlist of YouTube holds 5000 videos at most.
	maxPages = 100
)

// Client reads the YouTube Data API v3.
type Client struct {
	Key, BaseURL string
	HTTP         *http.Client
}

// NewClient returns a client of the public API for this key.
func NewClient(key string) *Client {
	return &Client{Key: key, BaseURL: "https://www.googleapis.com/youtube/v3", HTTP: &http.Client{Timeout: 30 * time.Second}}
}

// Search lists the videos of a playlist, of a channel or of a text search, with their details.
// Only a text search costs the 100 units of search.list: a channel is read through the playlist of its uploads.
func (c *Client) Search(ctx context.Context, in store.SearchInput) ([]store.DiscoveryVideo, error) {
	var ids []string
	var err error
	switch {
	case in.PlaylistID != "":
		// Its author orders a playlist as they like: an old video says nothing of the next ones.
		ids, err = c.listPlaylist(ctx, in.PlaylistID, in, false)
	case in.Query == "":
		var found channel
		if found, err = c.findChannel(ctx, in.ChannelID); err == nil {
			ids, err = c.listPlaylist(ctx, found.uploads, in, true)
		}
	default:
		ids, err = c.searchText(ctx, in)
	}
	if err != nil {
		return nil, err
	}
	return c.details(ctx, unique(ids))
}

func (c *Client) searchText(ctx context.Context, in store.SearchInput) ([]string, error) {
	channelID := in.ChannelID
	if strings.HasPrefix(channelID, "@") {
		found, err := c.findChannel(ctx, channelID)
		if err != nil {
			return nil, err
		}
		channelID = found.id
	}
	q := url.Values{"part": {"snippet"}, "type": {"video"}, "maxResults": {fmt.Sprint(pageSize)}, "order": {"date"}}
	for k, v := range map[string]string{
		"q": in.Query, "channelId": channelID, "publishedAfter": in.PublishedAfter, "publishedBefore": in.PublishedBefore,
		"regionCode": in.RegionCode, "relevanceLanguage": in.Language,
	} {
		if v != "" {
			q.Set(k, v)
		}
	}
	var result struct {
		Items []struct {
			ID struct {
				VideoID string `json:"videoId"`
			}
		}
	}
	if err := c.get(ctx, "/search", q, &result); err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(result.Items))
	for _, item := range result.Items {
		ids = append(ids, item.ID.VideoID)
	}
	return ids, nil
}

type channel struct{ id, uploads string }

// findChannel resolves an identifier (UC…) or a handle (@name).
func (c *Client) findChannel(ctx context.Context, reference string) (channel, error) {
	selector := "id"
	if strings.HasPrefix(reference, "@") {
		selector = "forHandle"
	}
	var result struct {
		Items []struct {
			ID             string
			ContentDetails struct {
				RelatedPlaylists struct{ Uploads string }
			}
		}
	}
	if err := c.get(ctx, "/channels", url.Values{"part": {"contentDetails"}, selector: {reference}}, &result); err != nil {
		return channel{}, err
	}
	if len(result.Items) == 0 || result.Items[0].ContentDetails.RelatedPlaylists.Uploads == "" {
		return channel{}, &Error{Code: codeNotFound, Message: "youtube channel not found"}
	}
	return channel{id: result.Items[0].ID, uploads: result.Items[0].ContentDetails.RelatedPlaylists.Uploads}, nil
}

// listPlaylist returns the videos published in the requested period, up to maxListed.
// When the newest come first, it stops at the first page that goes past the period.
func (c *Client) listPlaylist(ctx context.Context, playlistID string, in store.SearchInput, newestFirst bool) ([]string, error) {
	after, _ := time.Parse(time.RFC3339, in.PublishedAfter)
	before, _ := time.Parse(time.RFC3339, in.PublishedBefore)
	ids := []string{}
	page := ""
	for read := 1; ; read++ {
		q := url.Values{"part": {"contentDetails"}, "maxResults": {fmt.Sprint(pageSize)}, "playlistId": {playlistID}}
		if page != "" {
			q.Set("pageToken", page)
		}
		var result struct {
			NextPageToken string
			Items         []struct {
				ContentDetails struct{ VideoID, VideoPublishedAt string }
			}
		}
		if err := c.get(ctx, "/playlistItems", q, &result); err != nil {
			return nil, err
		}
		pastPeriod := false
		for _, item := range result.Items {
			published, err := time.Parse(time.RFC3339, item.ContentDetails.VideoPublishedAt)
			switch {
			case err != nil: // Private or deleted: YouTube no longer gives its date.
			case published.Before(after):
				pastPeriod = true
			case before.IsZero() || published.Before(before):
				ids = append(ids, item.ContentDetails.VideoID)
			}
		}
		page = result.NextPageToken
		if page == "" || (newestFirst && pastPeriod) || len(ids) >= maxListed || read == maxPages {
			return ids[:min(len(ids), maxListed)], nil
		}
	}
}

func (c *Client) details(ctx context.Context, ids []string) ([]store.DiscoveryVideo, error) {
	videos := make([]store.DiscoveryVideo, 0, len(ids))
	for start := 0; start < len(ids); start += pageSize {
		batch := ids[start:min(start+pageSize, len(ids))]
		var details struct {
			Items []struct {
				ID      string
				Snippet struct {
					Title, Description, ChannelID, ChannelTitle, PublishedAt, LiveBroadcastContent string

					Thumbnails struct {
						Medium  struct{ URL string }
						Default struct{ URL string }
					}
				}
				ContentDetails struct{ Duration string }
			}
		}
		if err := c.get(ctx, "/videos", url.Values{"part": {"snippet,contentDetails"}, "id": {strings.Join(batch, ",")}}, &details); err != nil {
			return nil, err
		}
		for _, item := range details.Items {
			if item.ID == "" {
				continue
			}
			thumb := item.Snippet.Thumbnails.Medium.URL
			if thumb == "" {
				thumb = item.Snippet.Thumbnails.Default.URL
			}
			live := item.Snippet.LiveBroadcastContent
			if live == "none" {
				live = ""
			}
			videos = append(videos, store.DiscoveryVideo{
				VideoID: item.ID, Title: item.Snippet.Title, Description: item.Snippet.Description,
				ChannelID: item.Snippet.ChannelID, ChannelTitle: item.Snippet.ChannelTitle, PublishedAt: item.Snippet.PublishedAt,
				Thumbnail: thumb, Duration: item.ContentDetails.Duration, LiveStatus: live,
			})
		}
	}
	return videos, nil
}

func (c *Client) get(ctx context.Context, path string, q url.Values, out any) error {
	q.Set("key", c.Key)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+path+"?"+q.Encode(), nil)
	if err != nil {
		return &Error{Code: codeRefused, Message: "youtube request invalid"}
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return &Error{Code: codeUnavailable, Message: "youtube unavailable"}
	}
	defer resp.Body.Close()
	body := io.LimitReader(resp.Body, 4<<20)
	if resp.StatusCode != http.StatusOK {
		return refusal(resp.StatusCode, body)
	}
	if err = json.NewDecoder(body).Decode(out); err != nil {
		return &Error{Code: codeUnavailable, Message: "youtube response invalid"}
	}
	return nil
}

func unique(ids []string) []string {
	seen := map[string]bool{"": true}
	kept := make([]string, 0, len(ids))
	for _, id := range ids {
		if !seen[id] {
			seen[id] = true
			kept = append(kept, id)
		}
	}
	return kept
}
