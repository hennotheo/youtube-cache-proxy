package discovery

import (
	"context"
	"errors"
	"fmt"
	"github.com/hennotheo/youtube-cache-proxy/internal/store"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestClientSearchAndDetails(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.URL.Query().Get("key") != "secret" {
			t.Error("missing API key")
		}
		switch r.URL.Path {
		case "/search":
			if r.URL.Query().Get("type") != "video" || r.URL.Query().Get("q") != "test" || r.URL.Query().Get("maxResults") != "50" {
				t.Error(r.URL)
			}
			w.Write([]byte(`{"items":[{"id":{"videoId":"abc123def45"}},{"id":{"videoId":"abc123def45"}}]}`))
		case "/videos":
			w.Write([]byte(`{"items":[{"id":"abc123def45","snippet":{"title":"Title","channelId":"channel","publishedAt":"2026-01-01T00:00:00Z"},"contentDetails":{"duration":"PT3M"}}]}`))
		default:
			t.Error(r.URL)
		}
	}))
	defer srv.Close()
	c := &Client{Key: "secret", BaseURL: srv.URL, HTTP: srv.Client()}
	videos, err := c.Search(context.Background(), store.SearchInput{Query: "test"})
	if err != nil || len(videos) != 1 || videos[0].Duration != "PT3M" || calls != 2 {
		t.Fatalf("%+v %v calls=%d", videos, err, calls)
	}
}

// youtube answers each path with its body and records the requests it received.
func youtube(t *testing.T, status int, answers map[string]string) (*Client, *[]*http.Request) {
	t.Helper()
	requests := &[]*http.Request{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*requests = append(*requests, r)
		body, ok := answers[r.URL.Path+"#"+r.URL.Query().Get("pageToken")]
		if !ok {
			t.Errorf("unexpected request %s", r.URL)
		}
		w.WriteHeader(status)
		w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return &Client{Key: "secret", BaseURL: srv.URL, HTTP: srv.Client()}, requests
}

func TestChannelIsReadThroughItsUploadsDownToTheDate(t *testing.T) {
	c, requests := youtube(t, http.StatusOK, map[string]string{
		"/channels#":         `{"items":[{"id":"UCx","contentDetails":{"relatedPlaylists":{"uploads":"UUx"}}}]}`,
		"/playlistItems#":    `{"nextPageToken":"two","items":[{"contentDetails":{"videoId":"new","videoPublishedAt":"2026-12-19T00:00:00Z"}}]}`,
		"/playlistItems#two": `{"nextPageToken":"three","items":[{"contentDetails":{"videoId":"edge","videoPublishedAt":"2026-12-01T00:00:00Z"}},{"contentDetails":{"videoId":"old","videoPublishedAt":"2026-11-01T00:00:00Z"}}]}`,
		"/videos#":           `{"items":[{"id":"new","snippet":{"title":"New","liveBroadcastContent":"none"}},{"id":"edge","snippet":{"title":"Edge","liveBroadcastContent":"upcoming"}}]}`,
	})
	videos, err := c.Search(context.Background(), store.SearchInput{ChannelID: "@name", PublishedAfter: "2026-12-01T00:00:00Z"})
	if err != nil || len(videos) != 2 || videos[0].LiveStatus != "" || videos[1].LiveStatus != "upcoming" {
		t.Fatalf("%+v %v", videos, err)
	}
	if len(*requests) != 4 {
		t.Fatalf("a page older than the date was read, or search.list was used: %d requests", len(*requests))
	}
	if q := (*requests)[0].URL.Query(); q.Get("forHandle") != "@name" || q.Has("id") {
		t.Fatal(q)
	}
	if q := (*requests)[3].URL.Query(); q.Get("id") != "new,edge" {
		t.Fatal(q)
	}
}

func TestPlaylistIsReadWhollyBecauseItsAuthorOrdersIt(t *testing.T) {
	c, _ := youtube(t, http.StatusOK, map[string]string{
		"/playlistItems#":    `{"nextPageToken":"two","items":[{"contentDetails":{"videoId":"old","videoPublishedAt":"2026-01-01T00:00:00Z"}}]}`,
		"/playlistItems#two": `{"items":[{"contentDetails":{"videoId":"new","videoPublishedAt":"2026-12-19T00:00:00Z"}}]}`,
		"/videos#":           `{"items":[{"id":"new","snippet":{"title":"New"}}]}`,
	})
	videos, err := c.Search(context.Background(), store.SearchInput{PlaylistID: "PLx", PublishedAfter: "2026-12-01T00:00:00Z"})
	if err != nil || len(videos) != 1 || videos[0].VideoID != "new" {
		t.Fatalf("%+v %v", videos, err)
	}
}

func TestEndlessPlaylistStops(t *testing.T) {
	c, requests := youtube(t, http.StatusOK, map[string]string{
		"/playlistItems#":      `{"nextPageToken":"again"}`,
		"/playlistItems#again": `{"nextPageToken":"again"}`,
	})
	videos, err := c.Search(context.Background(), store.SearchInput{PlaylistID: "PLx"})
	if err != nil || len(videos) != 0 || len(*requests) != maxPages {
		t.Fatalf("%d videos, %d requests, %v", len(videos), len(*requests), err)
	}
}

func TestDetailsAreAskedByBatchesOfFifty(t *testing.T) {
	items := make([]string, 60)
	for i := range items {
		items[i] = fmt.Sprintf(`{"contentDetails":{"videoId":"v%d","videoPublishedAt":"2026-12-19T00:00:00Z"}}`, i)
	}
	c, requests := youtube(t, http.StatusOK, map[string]string{
		"/playlistItems#": `{"items":[` + strings.Join(items, ",") + `]}`,
		"/videos#":        `{"items":[]}`,
	})
	if _, err := c.Search(context.Background(), store.SearchInput{PlaylistID: "PLx"}); err != nil {
		t.Fatal(err)
	}
	if len(*requests) != 3 {
		t.Fatalf("%d requests", len(*requests))
	}
}

func TestSearchPassesTheRegionTheLanguageAndTheChannelOfAHandle(t *testing.T) {
	c, requests := youtube(t, http.StatusOK, map[string]string{
		"/channels#": `{"items":[{"id":"UCx","contentDetails":{"relatedPlaylists":{"uploads":"UUx"}}}]}`,
		"/search#":   `{"items":[]}`,
	})
	if _, err := c.Search(context.Background(), store.SearchInput{Query: "test", ChannelID: "@name", RegionCode: "FR", Language: "fr"}); err != nil {
		t.Fatal(err)
	}
	if q := (*requests)[1].URL.Query(); q.Get("regionCode") != "FR" || q.Get("relevanceLanguage") != "fr" || q.Get("channelId") != "UCx" {
		t.Fatal(q)
	}
}

func TestClientErrorsAreSanitizedAndNamed(t *testing.T) {
	for _, test := range []struct {
		status              int
		body, code, message string
	}{
		{403, "secret", "youtube_refused", "youtube HTTP 403"},
		{403, `{"error":{"errors":[{"reason":"quotaExceeded"}]}}`, "quota_exceeded", "youtube quota exceeded"},
		{400, `{"error":{"errors":[{"reason":"badRequest"}],"details":[{"reason":"API_KEY_INVALID"}]}}`, "invalid_api_key", "youtube API key refused"},
		{403, `{"error":{"errors":[{"reason":"accessNotConfigured"}],"details":[{"reason":"SERVICE_DISABLED"}]}}`, "api_disabled", "youtube data API not enabled for this key"},
		{404, `{"error":{"errors":[{"reason":"playlistNotFound"}]}}`, "not_found", "youtube playlist not found"},
	} {
		c, _ := youtube(t, test.status, map[string]string{"/playlistItems#": test.body})
		_, err := c.Search(context.Background(), store.SearchInput{PlaylistID: "PLx"})
		var refusal *Error
		if !errors.As(err, &refusal) || refusal.Code != test.code || err.Error() != test.message {
			t.Errorf("%s: %#v", test.body, err)
		}
	}
}

func TestUnknownChannelIsNotFound(t *testing.T) {
	c, _ := youtube(t, http.StatusOK, map[string]string{"/channels#": `{}`})
	_, err := c.Search(context.Background(), store.SearchInput{ChannelID: "@nobody"})
	var refusal *Error
	if !errors.As(err, &refusal) || refusal.Code != "not_found" {
		t.Fatal(err)
	}
}
