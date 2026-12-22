package main

import (
	"encoding/json"
	"errors"
	"time"

	"github.com/Oschangkai/peekabell/internal/search"
)

func (a *app) notificationCount(run string) (int, error) {
	var count int
	err := a.db.QueryRow("SELECT count(*) FROM notifications WHERE run_id=?", run).Scan(&count)
	return count, err
}

func (a *app) claimNotification(id string) (int, string, error) {
	var attempts int
	var run string
	err := a.db.QueryRow(`UPDATE notifications SET status='sending',attempts=attempts+1
 WHERE listing_id=? AND (status='pending' OR (status='failed' AND retry_at<=?)) RETURNING attempts,run_id`, id, time.Now().UnixMilli()).Scan(&attempts, &run)
	return attempts, run, err
}

func (a *app) retryNotification(id string, at time.Time) error {
	_, err := a.db.Exec("UPDATE notifications SET status='failed',retry_at=? WHERE listing_id=?", at.UnixMilli(), id)
	return err
}

func (a *app) sent(id, run string, c *search.Config, mid int64, photos []string) error {
	tx, err := a.db.Begin()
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
	for offset := 0; offset < len(photos); {
		end := offset + albumSize(len(photos)-offset)
		if _, err = tx.Exec("INSERT INTO notification_parts(listing_id,part,photos) VALUES(?,?,?)", id, offset, encode(photos[offset:end])); err != nil {
			return err
		}
		offset = end
	}
	if err = addStats(tx, now.Format(time.DateOnly), counts{Delivered: 1}); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.total.Delivered++
	if run == a.run {
		a.last.Delivered++
	}
	return nil
}

func (a *app) loadDue(jobs chan<- string) error {
	rows, err := a.db.Query(`SELECT listing_id FROM notifications WHERE status='pending' OR (status='failed' AND retry_at<=?1)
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

type photoPart struct {
	offset, failures int
	photos           []string
}

func (a *app) duePhotos(id string) ([]photoPart, int64, int64, error) {
	rows, err := a.db.Query(`SELECT part,failures,photos,chat_id,message_id FROM notification_parts JOIN notifications USING(listing_id)
 WHERE listing_id=? AND notification_parts.retry_at<=? ORDER BY part`, id, time.Now().UnixMilli())
	if err != nil {
		return nil, 0, 0, err
	}
	defer rows.Close()
	var parts []photoPart
	var chat, mid int64
	for rows.Next() {
		var p photoPart
		var raw string
		if err := rows.Scan(&p.offset, &p.failures, &raw, &chat, &mid); err != nil {
			return nil, 0, 0, err
		}
		if err := json.Unmarshal([]byte(raw), &p.photos); err != nil {
			return nil, 0, 0, err
		}
		parts = append(parts, p)
	}
	return parts, chat, mid, rows.Err()
}

func (a *app) finishPart(id string, p photoPart, at time.Time) error {
	if at.IsZero() {
		_, err := a.db.Exec("DELETE FROM notification_parts WHERE listing_id=? AND part=?", id, p.offset)
		return err
	}
	_, err := a.db.Exec("UPDATE notification_parts SET failures=?,retry_at=? WHERE listing_id=? AND part=?", p.failures, at.UnixMilli(), id, p.offset)
	return err
}

func (a *app) restorePause() error {
	var until int64
	if err := a.db.QueryRow("SELECT until_ms FROM telegram_pause").Scan(&until); err != nil {
		return err
	}
	if until > a.retryAfter.UnixMilli() {
		a.retryAfter = time.UnixMilli(until)
	}
	return nil
}

func (a *app) savePause() {
	if _, e := a.db.Exec("UPDATE telegram_pause SET until_ms=max(until_ms,?)", a.retryAfter.UnixMilli()); e != nil {
		dbLog.warn("pause_failed", "無法保存 Telegram 冷卻時間", "error", e)
	}
}
