PRAGMA foreign_keys=ON;
PRAGMA busy_timeout=5000;
CREATE TABLE IF NOT EXISTS listings(
 id TEXT PRIMARY KEY, last_seen_at INTEGER NOT NULL, detail_at INTEGER,
 title TEXT,url TEXT,rent INTEGER,summary TEXT,photos TEXT,detail TEXT
);
CREATE INDEX IF NOT EXISTS last_seen ON listings(last_seen_at);
CREATE TABLE IF NOT EXISTS listing_facts(
 listing_id TEXT PRIMARY KEY REFERENCES listings ON DELETE CASCADE,
 attributes TEXT NOT NULL,latitude REAL,longitude REAL
);
CREATE TABLE IF NOT EXISTS rent_history(
 listing_id TEXT REFERENCES listings ON DELETE CASCADE,
 observed_at INTEGER NOT NULL,rent INTEGER NOT NULL,PRIMARY KEY(listing_id,observed_at)
);
CREATE TABLE IF NOT EXISTS favorites(
 listing_id TEXT PRIMARY KEY REFERENCES listings,added_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS baseline_ids(listing_id TEXT PRIMARY KEY);
CREATE TABLE IF NOT EXISTS notifications(
 listing_id TEXT PRIMARY KEY,status TEXT NOT NULL CHECK(status IN ('pending','sending','failed','sent')),
 run_id TEXT,filter_names TEXT,attempts INTEGER DEFAULT 0,retry_at INTEGER,sent_at INTEGER,chat_id INTEGER,message_id INTEGER,highlights TEXT
);
CREATE INDEX IF NOT EXISTS due ON notifications(status,retry_at);
CREATE TABLE IF NOT EXISTS daily_stats(
 local_date TEXT PRIMARY KEY,scraped INTEGER NOT NULL DEFAULT 0,filtered INTEGER NOT NULL DEFAULT 0,delivered INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS scan_state(
 id INTEGER PRIMARY KEY CHECK(id=1),
 initial_complete INTEGER NOT NULL CHECK(initial_complete IN (0,1))
);
-- Only the old schema used daily_stats as the completion marker.
INSERT OR IGNORE INTO scan_state(id, initial_complete)
 SELECT 1, EXISTS(SELECT 1 FROM daily_stats);
CREATE TABLE IF NOT EXISTS throttle(id INTEGER PRIMARY KEY CHECK(id=1),next_at INTEGER NOT NULL,round_at INTEGER NOT NULL DEFAULT 0);
INSERT OR IGNORE INTO throttle VALUES(1,0,0);
CREATE TABLE IF NOT EXISTS notification_parts(
 listing_id TEXT NOT NULL REFERENCES notifications(listing_id),
 part INTEGER NOT NULL, photos TEXT NOT NULL,
 failures INTEGER NOT NULL DEFAULT 0,retry_at INTEGER NOT NULL DEFAULT 0,
 PRIMARY KEY(listing_id,part)
);
CREATE INDEX IF NOT EXISTS parts_due ON notification_parts(retry_at);
CREATE TABLE IF NOT EXISTS telegram_pause(id INTEGER PRIMARY KEY CHECK(id=1),until_ms INTEGER NOT NULL);
INSERT OR IGNORE INTO telegram_pause VALUES(1,0);
CREATE TABLE IF NOT EXISTS album_links(
 listing_id TEXT PRIMARY KEY REFERENCES listings(id) ON DELETE CASCADE,
 message_id INTEGER NOT NULL
);
