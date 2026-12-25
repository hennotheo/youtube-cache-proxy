-- Every video page opened by the discovery: it bounds the pages of a day and the tries of a video.
CREATE TABLE discovery_page_reads (
 id INTEGER PRIMARY KEY,
 video_id TEXT NOT NULL REFERENCES discovery_videos(video_id),
 read_at TEXT NOT NULL
);
CREATE INDEX idx_discovery_page_reads_at ON discovery_page_reads(read_at);
CREATE INDEX idx_discovery_page_reads_video ON discovery_page_reads(video_id);
