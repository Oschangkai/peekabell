package store

import (
	"database/sql"
	"testing"
)

func TestStatsRename(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.Exec("CREATE TABLE daily_stats(local_date TEXT PRIMARY KEY,crawled INTEGER,filtered INTEGER,delivered INTEGER); INSERT INTO daily_stats VALUES('2026-12-21',42,2,3)")
	if err != nil {
		t.Fatal(err)
	}
	if err := Initialize(db); err != nil {
		t.Fatal(err)
	}
	if err := Initialize(db); err != nil {
		t.Fatal(err)
	}
	var scraped, complete int
	if err := db.QueryRow("SELECT scraped,initial_complete FROM daily_stats,scan_state").Scan(&scraped, &complete); err != nil || scraped != 42 || complete != 1 {
		t.Fatal(scraped, complete, err)
	}
}

func TestHighlightMigration(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err = Initialize(db); err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec("ALTER TABLE notifications DROP COLUMN highlights; INSERT INTO notifications(listing_id,status) VALUES('old','sent')")
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err = Initialize(db); err != nil {
			t.Fatal(err)
		}
	}
	_, _, h, err := ListingState(db, "old", false)
	if err != nil || len(h) != 0 {
		t.Fatal(h, err)
	}
}
