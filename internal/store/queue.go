package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/Oschangkai/peekabell/internal/search"
)

func NotificationCount(db *sql.DB, run string) (int, error) {
	var count int
	err := db.QueryRow("SELECT count(*) FROM notifications WHERE run_id=?", run).Scan(&count)
	return count, err
}

func ClaimNotification(db *sql.DB, id string) (int, string, error) {
	var attempts int
	var run string
	err := db.QueryRow(`UPDATE notifications SET status='sending',attempts=attempts+1
 WHERE listing_id=? AND (status='pending' OR (status='failed' AND retry_at<=?)) RETURNING attempts,run_id`, id, time.Now().UnixMilli()).Scan(&attempts, &run)
	return attempts, run, err
}

func RetryNotification(db *sql.DB, id string, at time.Time) error {
	_, err := db.Exec("UPDATE notifications SET status='failed',retry_at=? WHERE listing_id=?", at.UnixMilli(), id)
	return err
}

func MarkSent(db *sql.DB, id string, c *search.Config, mid int64, batches [][]string) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := time.Now().In(c.Zone)
	res, err := tx.Exec("UPDATE notifications SET status='sent',sent_at=?,chat_id=?,message_id=?,retry_at=NULL WHERE listing_id=? AND status='sending'", now.UnixMilli(), c.Telegram.Chat, mid, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return errors.New("通知狀態已變更")
	}
	// Commit the immutable photo batches together with the main receipt.
	offset := 0
	for _, photos := range batches {
		if _, err = tx.Exec("INSERT INTO notification_parts(listing_id,part,photos) VALUES(?,?,?)", id, offset, encode(photos)); err != nil {
			return err
		}
		offset += len(photos)
	}
	if err = AddStats(tx, now.Format(time.DateOnly), Counts{Delivered: 1}); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	return nil
}

func LoadDue(db *sql.DB, jobs chan<- string) error {
	rows, err := db.Query(`SELECT listing_id FROM notifications WHERE status='pending' OR (status='failed' AND retry_at<=?1)
 OR listing_id IN (SELECT listing_id FROM notification_parts WHERE retry_at<=?1)
 ORDER BY rowid LIMIT ?2`, time.Now().UnixMilli(), cap(jobs)-len(jobs))
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			return err
		}
		jobs <- id
	}
	return rows.Err()
}

type PhotoPart struct {
	MessageID        int64
	Offset, Failures int
	Photos           []string
}

func DuePhotos(db *sql.DB, id string) ([]PhotoPart, int64, int64, error) {
	rows, err := db.Query(`SELECT part,failures,photos,chat_id,message_id FROM notification_parts JOIN notifications USING(listing_id)
 WHERE listing_id=? AND notification_parts.retry_at<=? ORDER BY part`, id, time.Now().UnixMilli())
	if err != nil {
		return nil, 0, 0, err
	}
	defer rows.Close()
	var parts []PhotoPart
	var chat, mid int64
	for rows.Next() {
		var p PhotoPart
		var raw string
		if err := rows.Scan(&p.Offset, &p.Failures, &raw, &chat, &mid); err != nil {
			return nil, 0, 0, err
		}
		if err := json.Unmarshal([]byte(raw), &p.Photos); err != nil {
			return nil, 0, 0, err
		}
		parts = append(parts, p)
	}
	return parts, chat, mid, rows.Err()
}

func FinishPart(db *sql.DB, id string, p PhotoPart, at time.Time) error {
	if at.IsZero() {
		tx, err := db.Begin()
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if p.Offset == 0 && p.MessageID > 0 {
			if _, err = tx.Exec("INSERT OR REPLACE INTO album_links(listing_id,message_id) VALUES(?,?)", id, p.MessageID); err != nil {
				return err
			}
		}
		if _, err = tx.Exec("DELETE FROM notification_parts WHERE listing_id=? AND part=?", id, p.Offset); err != nil {
			return err
		}
		return tx.Commit()
	}
	_, err := db.Exec("UPDATE notification_parts SET failures=?,retry_at=? WHERE listing_id=? AND part=?", p.Failures, at.UnixMilli(), id, p.Offset)
	return err
}

func RestorePause(db *sql.DB) (time.Time, error) {
	var until int64
	err := db.QueryRow("SELECT until_ms FROM telegram_pause").Scan(&until)
	return time.UnixMilli(until), err
}
func SavePause(db *sql.DB, until time.Time) error {
	_, err := db.Exec("UPDATE telegram_pause SET until_ms=max(until_ms,?)", until.UnixMilli())
	return err
}

// PhotoOrigin falls back to the notification for single photos and older albums.
func PhotoOrigin(db *sql.DB, id string, chat int64) (int64, error) {
	var mid int64
	err := db.QueryRow(`SELECT coalesce(a.message_id,n.message_id,0) FROM notifications n
 LEFT JOIN album_links a USING(listing_id) WHERE n.listing_id=? AND n.chat_id=? AND n.status='sent'`, id, chat).Scan(&mid)
	if err == sql.ErrNoRows {
		return 0, nil
	}
	return mid, err
}
