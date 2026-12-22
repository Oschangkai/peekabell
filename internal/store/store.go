package store

import (
	"database/sql"
	_ "embed"
	"encoding/json"
	"errors"
	"strings"
	"time"

	_ "modernc.org/sqlite"

	"github.com/Oschangkai/peekabell/internal/search"
)

//go:embed schema.sql
var schema string

func Initialize(db *sql.DB) error {
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(schema); err != nil {
		return err
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var legacy bool
	if err = tx.QueryRow("SELECT EXISTS(SELECT 1 FROM pragma_table_info('daily_stats') WHERE name='crawled')").Scan(&legacy); err != nil {
		return err
	}
	if legacy {
		if _, err = tx.Exec("ALTER TABLE daily_stats RENAME COLUMN crawled TO scraped"); err != nil {
			return err
		}
	}
	var hasHighlights bool
	if err = tx.QueryRow("SELECT EXISTS(SELECT 1 FROM pragma_table_info('notifications') WHERE name='highlights')").Scan(&hasHighlights); err != nil {
		return err
	}
	if !hasHighlights {
		if _, err = tx.Exec("ALTER TABLE notifications ADD COLUMN highlights TEXT"); err != nil {
			return err
		}
	}
	if _, err = tx.Exec("UPDATE notifications SET status='pending' WHERE status='sending'"); err != nil {
		return err
	}
	return tx.Commit()
}

func encode(x any) string { b, _ := json.Marshal(x); return string(b) }
func Load(db *sql.DB, id string) (search.Listing, error) {
	l := search.Listing{ID: id}
	var s, p, d string
	err := db.QueryRow(`SELECT last_seen_at,coalesce(detail_at,0),title,url,coalesce(rent,0),summary,photos,detail FROM listings WHERE id=?`, id).Scan(&l.Seen, &l.DetailAt, &l.Title, &l.URL, &l.Rent, &s, &p, &d)
	if err != nil {
		return l, err
	}
	err = errors.Join(json.Unmarshal([]byte(s), &l.Summary), json.Unmarshal([]byte(p), &l.Photos), json.Unmarshal([]byte(d), &l.Detail))
	return l, err
}

func Save(db *sql.DB, l search.Listing, filteredOn string) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if filteredOn != "" {
		if err = AddStats(tx, filteredOn, Counts{Filtered: 1}); err != nil {
			return err
		}
	}
	var seen int64
	var rent int
	err = tx.QueryRow("SELECT last_seen_at,coalesce(rent,0) FROM listings WHERE id=?", l.ID).Scan(&seen, &rent)
	if err != nil && err != sql.ErrNoRows {
		return err
	}
	if seen > l.Seen {
		return tx.Commit()
	}
	if l.Rent == 0 {
		l.Rent = rent
	}
	_, err = tx.Exec(`INSERT INTO listings VALUES(?,?,nullif(?,0),?,?,nullif(?,0),?,?,?)
 ON CONFLICT(id) DO UPDATE SET last_seen_at=excluded.last_seen_at,detail_at=excluded.detail_at,
 title=excluded.title,url=excluded.url,rent=excluded.rent,summary=excluded.summary,photos=excluded.photos,detail=excluded.detail`,
		l.ID, l.Seen, l.DetailAt, l.Title, l.URL, l.Rent, encode(l.Summary), encode(l.Photos), encode(l.Detail))
	if err != nil {
		return err
	}
	if rent != l.Rent {
		if _, err = tx.Exec("INSERT INTO rent_history VALUES(?,?,?)", l.ID, l.Seen, l.Rent); err != nil {
			return err
		}
	}
	f := l.Facts()
	f.Evaluation = l.Evaluation
	if _, err = tx.Exec("INSERT OR REPLACE INTO listing_facts VALUES(?,?,nullif(?,0),nullif(?,0))", l.ID, encode(f), l.Lat, l.Lng); err != nil {
		return err
	}
	return tx.Commit()
}

func Finish(db *sql.DB, c *search.Config, run string, matched map[string]search.Matches) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var first bool
	if err = tx.QueryRow("SELECT initial_complete=0 FROM scan_state WHERE id=1").Scan(&first); err != nil {
		return err
	}
	for id, names := range matched {
		if first && !c.NotifyOnFirstScan {
			_, err = tx.Exec("INSERT OR IGNORE INTO baseline_ids VALUES(?)", id)
		} else {
			_, err = tx.Exec(`INSERT OR IGNORE INTO notifications(listing_id,status,run_id,filter_names,highlights)
 SELECT ?1,'pending',?2,?3,CASE WHEN ?4 THEN
 (SELECT json_extract(attributes,'$.evaluation.highlights') FROM listing_facts WHERE listing_id=?1) END
 WHERE NOT EXISTS(SELECT 1 FROM baseline_ids WHERE listing_id=?1)`, id, run, encodeMatches(names), len(c.Preferences) > 0)
		}
		if err != nil {
			return err
		}
	}
	if first {
		if _, err = tx.Exec("UPDATE scan_state SET initial_complete=1 WHERE id=1"); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func Cleanup(db *sql.DB, now time.Time) error {
	_, err := db.Exec(`DELETE FROM listings WHERE last_seen_at<? AND id NOT IN (SELECT listing_id FROM favorites)
 AND id NOT IN (SELECT listing_id FROM notifications WHERE status!='sent')
 AND id NOT IN (SELECT listing_id FROM notification_parts);
 UPDATE notifications SET run_id=NULL,filter_names=NULL,highlights=NULL,attempts=NULL,retry_at=NULL,sent_at=NULL,chat_id=NULL,message_id=NULL
 WHERE status='sent' AND run_id IS NOT NULL AND listing_id NOT IN (SELECT id FROM listings)`, now.Add(-90*24*time.Hour).UnixMilli())
	return err
}

type RentChange struct {
	At   time.Time
	Rent int
	Diff *int
}

func GetRentHistory(db *sql.DB, id string, offset, limit int) ([]RentChange, error) {
	rows, err := db.Query(`SELECT observed_at,rent,rent-lag(rent) OVER(ORDER BY observed_at)
 FROM rent_history WHERE listing_id=? ORDER BY observed_at DESC LIMIT ? OFFSET ?`, id, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var entries []RentChange
	for rows.Next() {
		var ms int64
		var entry RentChange
		if err := rows.Scan(&ms, &entry.Rent, &entry.Diff); err != nil {
			return nil, err
		}
		entry.At = time.UnixMilli(ms)
		entries = append(entries, entry)
	}
	return entries, rows.Err()
}

type Favorite struct {
	ID, Title  string
	Rent       int
	Highlights int
}

func GetFavorites(db *sql.DB, offset, limit int) ([]Favorite, error) {
	rows, err := db.Query(`SELECT id,title,coalesce(rent,0),
 coalesce(json_array_length(f.attributes,'$.evaluation.highlights'),0)
 FROM listings JOIN favorites ON id=favorites.listing_id LEFT JOIN listing_facts f ON f.listing_id=id
 ORDER BY added_at DESC,id LIMIT ? OFFSET ?`, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var entries []Favorite
	for rows.Next() {
		var item Favorite
		if err := rows.Scan(&item.ID, &item.Title, &item.Rent, &item.Highlights); err != nil {
			return nil, err
		}
		entries = append(entries, item)
	}
	return entries, rows.Err()
}

func SetFavorite(db *sql.DB, id string, enabled bool) error {
	if enabled {
		_, err := db.Exec("INSERT OR IGNORE INTO favorites VALUES(?,?)", id, time.Now().UnixMilli())
		return err
	}
	_, err := db.Exec("DELETE FROM favorites WHERE listing_id=?", id)
	return err
}

func encodeMatches(groups search.Matches) string {
	if names, ok := groups[""]; ok && len(groups) == 1 {
		return encode(names)
	}
	return encode(groups)
}

func ListingState(db *sql.DB, id string, latest bool) (bool, search.Matches, []search.Highlight, error) {
	var fav bool
	var raw string
	var names search.Matches
	var highlights []search.Highlight
	var saved sql.NullString
	err := db.QueryRow(`SELECT EXISTS(SELECT 1 FROM favorites WHERE listing_id=?1),
 coalesce((SELECT filter_names FROM notifications WHERE listing_id=?1),'[]'),
 CASE WHEN ?2 THEN (SELECT json_extract(attributes,'$.evaluation.highlights') FROM listing_facts WHERE listing_id=?1)
 ELSE (SELECT highlights FROM notifications WHERE listing_id=?1) END`, id, latest).Scan(&fav, &raw, &saved)
	if err == nil && saved.Valid {
		err = json.Unmarshal([]byte(saved.String), &highlights)
	}
	if err == nil {
		if strings.HasPrefix(raw, "[") {
			var legacy []string
			err = json.Unmarshal([]byte(raw), &legacy)
			names = search.Matches{"": legacy}
		} else {
			err = json.Unmarshal([]byte(raw), &names)
		}
	}
	return fav, names, highlights, err
}

func ArchivedListing(db *sql.DB, id string) (bool, error) {
	var archived bool
	err := db.QueryRow(`SELECT (EXISTS(SELECT 1 FROM baseline_ids WHERE listing_id=?)
 OR EXISTS(SELECT 1 FROM notifications WHERE listing_id=? AND status='sent'))
 AND NOT EXISTS(SELECT 1 FROM favorites WHERE listing_id=?)`, id, id, id).Scan(&archived)
	return archived, err
}
