package main

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/Oschangkai/peekabell/internal/store"
	"github.com/Oschangkai/peekabell/internal/telegram"
)

func (a *app) deliver(ctx context.Context, id string) error {
	c := a.cfg.Load()
	if c.Telegram.Chat == 0 {
		return nil
	}
	attempts, run, err := store.ClaimNotification(a.db, id)
	if errors.Is(err, sql.ErrNoRows) {
		parts, chat, mid, e := store.DuePhotos(a.db, id)
		if e != nil {
			return e
		}
		if len(parts) == 0 {
			return err
		}
		return a.deliverPhotos(ctx, id, parts, chat, mid)
	}
	if err != nil {
		return err
	}
	l, err := store.Load(a.db, id)
	c = a.cfg.Load()
	var mid int64
	var photos []string
	if err == nil {
		text, k := a.card(l, c.Telegram.Format)
		mid, photos, err = a.bot.PostCard(ctx, c.Telegram.Chat, l.Photos, text, k)
	}
	if err != nil {
		delay := retryDelay(attempts)
		if pause := a.pauseOnLimit(err); pause > 0 {
			delay = max(delay, pause)
		}
		saveErr := store.RetryNotification(a.db, id, time.Now().Add(delay))
		notifyLog.warn("delivery_failed", "物件通知未送達", "run", run, "listing", id, "attempt", attempts, "delay", delay, "error", err)
		return errors.Join(err, saveErr)
	}
	var batches [][]string
	for rest := photos; len(rest) > 0; {
		size := telegram.AlbumSize(len(rest))
		batches = append(batches, rest[:size])
		rest = rest[size:]
	}
	if err = store.MarkSent(a.db, id, c, mid, batches); err != nil {
		return err
	}
	a.mu.Lock()

	a.total.Delivered++
	if run == a.run {
		a.last.Delivered++
	}
	a.mu.Unlock()
	notifyLog.info("delivered", "物件通知已送達", "run", run, "listing", id)
	if len(photos) > 0 {
		parts, chat, origin, e := store.DuePhotos(a.db, id)
		if e != nil {
			return e
		}
		if e = a.deliverPhotos(ctx, id, parts, chat, origin); e != nil {
			return e
		}
		if time.Now().Before(a.retryAfter) {
			return nil
		}
	}
	if l.Lat != 0 && l.Lng != 0 {
		if telegram.Wait(ctx, time.Second) != nil {
			return nil
		}
		if e := a.bot.Call(ctx, "sendLocation", telegram.Fields{"chat_id": c.Telegram.Chat, "latitude": l.Lat, "longitude": l.Lng}, nil); e != nil {
			a.pauseOnLimit(e)
			notifyLog.warn("location_failed", "座標傳送失敗", "run", run, "listing", id, "error", e)
		}
	}
	return nil
}

// The durable queue is SQLite. Only a bounded batch of IDs is in memory.
func (a *app) drain(ctx context.Context) error {
	if a.cfg.Load().Telegram.Chat == 0 {
		return nil
	}
	until, err := store.RestorePause(a.db)
	if err != nil {
		return err
	}
	if until.After(a.retryAfter) {
		a.retryAfter = until
	}
	jobs := make(chan string, 64)
	for {
		if time.Now().Before(a.retryAfter) {
			return nil
		}
		if err := store.LoadDue(a.db, jobs); err != nil {
			return err
		}
		if len(jobs) == 0 {
			return nil
		}
		for len(jobs) > 0 {
			if time.Now().Before(a.retryAfter) {
				return nil
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if err := a.deliver(ctx, <-jobs); err != nil {
				return err
			}
			if err := telegram.Wait(ctx, time.Second); err != nil {
				return err
			}
		}
	}
}

func retryDelay(attempt int) time.Duration {
	return time.Minute << min(max(attempt-1, 0), 4)
}

func (a *app) pauseOnLimit(err error) time.Duration {
	api, ok := err.(telegram.APIError)
	if !ok || (api.Code != 429 && api.Retry <= 0) {
		return 0
	}
	delay := time.Duration(api.Retry) * time.Second
	if delay <= 0 {
		delay = time.Minute
	}
	a.retryAfter = time.Now().Add(delay)
	if e := store.SavePause(a.db, a.retryAfter); e != nil {
		dbLog.warn("pause_failed", "無法保存 Telegram 冷卻時間", "error", e)
	}
	return delay
}

func (a *app) deliverPhotos(ctx context.Context, id string, parts []store.PhotoPart, chat, mid int64) error {
	for _, p := range parts {
		if err := telegram.Wait(ctx, time.Second); err != nil {
			return err
		}
		var err error
		if len(p.Photos) == 1 {
			l, e := store.Load(a.db, id)
			if e != nil {
				return e
			}
			text, k := a.card(l, a.cfg.Load().Telegram.Format)
			err = a.bot.EditCover(ctx, chat, mid, p.Photos[0], text, k)
		} else {
			p.MessageID, err = a.bot.SendAlbum(ctx, chat, mid, p.Photos)
		}
		if ctx.Err() != nil && err != nil {
			return ctx.Err()
		}
		if err == nil {
			if e := store.FinishPart(a.db, id, p, time.Time{}); e != nil {
				return e
			}
			notifyLog.info("photos_sent", "圖片送達", "listing", id, "offset", p.Offset, "count", len(p.Photos))
			continue
		}
		pause := a.pauseOnLimit(err)
		if pause == 0 {
			p.Failures++
		}
		delay := max(retryDelay(p.Failures), pause)
		notifyLog.warn("album_failed", "圖片等待重試", "listing", id, "offset", p.Offset, "count", len(p.Photos), "delay", delay, "error", err)
		if e := store.FinishPart(a.db, id, p, time.Now().Add(delay)); e != nil {
			return e
		}
		if pause > 0 {
			return nil
		}
	}
	return nil
}
