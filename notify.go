package main

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

func (a *app) deliver(ctx context.Context, id string) error {
	c := a.cfg.Load()
	if c.Telegram.Chat == 0 {
		return nil
	}
	attempts, run, err := a.claimNotification(id)
	if errors.Is(err, sql.ErrNoRows) {
		parts, chat, mid, e := a.duePhotos(id)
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
	l, err := load(a.db, id)
	c = a.cfg.Load()
	var mid int64
	var photos []string
	if err == nil {
		text, k := a.card(l, c.Telegram.Format)
		mid, photos, err = a.bot.postCard(ctx, c.Telegram.Chat, l.Photos, text, k)
	}
	if err != nil {
		delay := retryDelay(attempts)
		if pause := a.pauseOnLimit(err); pause > 0 {
			delay = max(delay, pause)
		}
		saveErr := a.retryNotification(id, time.Now().Add(delay))
		notifyLog.warn("delivery_failed", "物件通知未送達", "run", run, "listing", id, "attempt", attempts, "delay", delay, "error", err)
		return errors.Join(err, saveErr)
	}
	if err = a.sent(id, run, c, mid, photos); err != nil {
		return err
	}
	notifyLog.info("delivered", "物件通知已送達", "run", run, "listing", id)
	if len(photos) > 0 {
		parts, chat, origin, e := a.duePhotos(id)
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
		if wait(ctx, time.Second) != nil {
			return nil
		}
		if e := a.bot.call(ctx, "sendLocation", fields{"chat_id": c.Telegram.Chat, "latitude": l.Lat, "longitude": l.Lng}, nil); e != nil {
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
	if err := a.restorePause(); err != nil {
		return err
	}
	jobs := make(chan string, 64)
	for {
		if time.Now().Before(a.retryAfter) {
			return nil
		}
		if err := a.loadDue(jobs); err != nil {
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
			if err := wait(ctx, time.Second); err != nil {
				return err
			}
		}
	}
}

func retryDelay(attempt int) time.Duration {
	return time.Minute << min(max(attempt-1, 0), 4)
}

func (a *app) pauseOnLimit(err error) time.Duration {
	api, ok := err.(apiError)
	if !ok || (api.Code != 429 && api.Retry <= 0) {
		return 0
	}
	delay := time.Duration(api.Retry) * time.Second
	if delay <= 0 {
		delay = time.Minute
	}
	a.retryAfter = time.Now().Add(delay)
	a.savePause()
	return delay
}

func (a *app) deliverPhotos(ctx context.Context, id string, parts []photoPart, chat, mid int64) error {
	for _, p := range parts {
		if err := wait(ctx, time.Second); err != nil {
			return err
		}
		var err error
		if len(p.photos) == 1 {
			l, e := load(a.db, id)
			if e != nil {
				return e
			}
			text, k := a.card(l, a.cfg.Load().Telegram.Format)
			err = a.bot.editCover(ctx, chat, mid, p.photos[0], text, k)
		} else {
			err = a.bot.sendPhotos(ctx, chat, mid, p.photos)
		}
		if ctx.Err() != nil && err != nil {
			return ctx.Err()
		}
		if err == nil {
			if e := a.finishPart(id, p, time.Time{}); e != nil {
				return e
			}
			notifyLog.info("photos_sent", "圖片送達", "listing", id, "offset", p.offset, "count", len(p.photos))
			continue
		}
		pause := a.pauseOnLimit(err)
		if pause == 0 {
			p.failures++
		}
		delay := max(retryDelay(p.failures), pause)
		notifyLog.warn("album_failed", "圖片等待重試", "listing", id, "offset", p.offset, "count", len(p.photos), "delay", delay, "error", err)
		if e := a.finishPart(id, p, time.Now().Add(delay)); e != nil {
			return e
		}
		if pause > 0 {
			return nil
		}
	}
	return nil
}
