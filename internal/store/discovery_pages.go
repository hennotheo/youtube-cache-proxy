package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

// maxPageReads gives up a page that does not open, as that of a members-only video.
const maxPageReads = 2

// StartPageRead picks the most recent video that only a list described, one never tried before the others, and records that its page is about to be opened.
// The limit covers the downloads of the day too: pages only take what they leave.
// ErrNotFound means that there is nothing to open now: no such video, that limit, the pause of the service,
// or a batch of downloads, which goes first.
func (s *Store) StartPageRead(ctx context.Context, maxPer24Hours int) (DiscoveryVideo, error) {
	now := time.Now().UTC()
	var v DiscoveryVideo
	var id, raw string
	err := s.db.QueryRowContext(ctx, `INSERT INTO discovery_page_reads(video_id,read_at)
		SELECT v.video_id, ? FROM discovery_videos v
		WHERE json_extract(v.metadata,'$.partial') = 1 AND coalesce(json_extract(v.metadata,'$.liveStatus'),'') = ''
			AND (SELECT COUNT(*) FROM discovery_page_reads r WHERE r.video_id = v.video_id) < ?
			AND (SELECT COUNT(*) FROM discovery_page_reads WHERE read_at > ?)
				+ (SELECT COUNT(*) FROM download_attempts WHERE started_at > strftime('%Y-%m-%dT%H:%M:%fZ', 'now', '-24 hours')) < ?
			AND (SELECT is_paused FROM worker_state WHERE id = 1) = 0
			AND NOT EXISTS(SELECT 1 FROM download_runs WHERE status = 'active')
		ORDER BY (SELECT COUNT(*) FROM discovery_page_reads r WHERE r.video_id = v.video_id), v.published_at DESC, v.video_id LIMIT 1
		RETURNING video_id`, canonicalDiscoveryTime(now.Format(time.RFC3339Nano)), maxPageReads,
		canonicalDiscoveryTime(now.Add(-24*time.Hour).Format(time.RFC3339Nano)), maxPer24Hours).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return v, ErrNotFound
	}
	if err != nil {
		return v, err
	}
	if err = s.db.QueryRowContext(ctx, "SELECT metadata FROM discovery_videos WHERE video_id=?", id).Scan(&raw); err != nil {
		return v, err
	}
	return v, json.Unmarshal([]byte(raw), &v)
}

// ForgetPageRead takes back the last try of a video that YouTube refused for another reason than the video.
func (s *Store) ForgetPageRead(ctx context.Context, videoID string) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM discovery_page_reads WHERE id=(SELECT MAX(id) FROM discovery_page_reads WHERE video_id=?)", videoID)
	return err
}

// SaveDiscovery replaces what the cache says of a video that a search already found.
func (s *Store) SaveDiscovery(ctx context.Context, v DiscoveryVideo) error {
	v.CachedAt = time.Now().UTC().Format(time.RFC3339Nano)
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, "UPDATE discovery_videos SET channel_id=?,published_at=?,metadata=? WHERE video_id=?",
		v.ChannelID, canonicalDiscoveryTime(v.PublishedAt), string(raw), v.VideoID)
	return err
}
