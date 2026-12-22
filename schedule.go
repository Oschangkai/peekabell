package main

import (
	"context"
	"sync"
	"time"
)

const defaultSchedule = "@every 30m"

func (c *config) nextScrape(now time.Time) time.Time {
	if c.Telegram.Chat == 0 {
		return time.Time{}
	}
	if c.timer == nil {
		return now.Add(roundGap)
	}
	return c.timer.Next(now.In(c.zone))
}

func (a *app) serve(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	defer func() { cancel(); wg.Wait() }()
	a.registerCommands(ctx)
	telegramLog.info("poll_started", "開始接收 Telegram 指令", "id_only", len(a.admins) == 0)
	updates := make(chan update)
	wg.Go(func() { a.poll(ctx, updates) })
	if len(a.admins) == 0 {
		for {
			select {
			case <-ctx.Done():
				return nil
			case u := <-updates:
				a.handle(ctx, u)
			}
		}
	}
	wake := make(chan struct{}, 1)
	wg.Go(func() {
		for {
			if err := a.drain(ctx); err != nil && ctx.Err() == nil {
				notifyLog.warn("queue_paused", "通知暫停", "error", err)
			}
			select {
			case <-ctx.Done():
				return
			case <-wake:
			case <-time.After(30 * time.Second):
			}
		}
	})

	done := make(chan bool, 1)
	busy := false
	scheduleNext := func(c *config) time.Time {
		next := c.nextScrape(time.Now())
		if next.IsZero() {
			scheduleLog.info("unbound", "等待 /bind，尚未啟用排程")
		} else {
			scheduleLog.info("next", "下次排程", "schedule", c.Schedule, "at", next.In(c.zone).Format(time.RFC3339))
		}
		return next
	}
	c := a.cfg.Load()
	var next time.Time
	if c.ScrapeOnStartup && c.Telegram.Chat != 0 {
		scheduleLog.info("startup", "啟動時觸發搜尋")
		next = time.Now()
	} else {
		next = scheduleNext(c)
	}
	var pending scrapePrompt
	for {
		var tick <-chan time.Time
		if !next.IsZero() {
			tick = time.After(time.Until(next))
		}
		var opts scrapeOptions
		select {
		case <-ctx.Done():
			return nil
		case u := <-updates:
			before := a.cfg.Load()
			var start bool
			opts, start = a.handleUpdate(ctx, u, busy, &pending)
			after := a.cfg.Load()
			if before.Schedule != after.Schedule || before.Telegram.Chat != after.Telegram.Chat {
				next = scheduleNext(after)
			}
			if !start {
				continue
			}
		case success := <-done:
			busy = false
			if c := a.cfg.Load(); success && c.timer == nil {
				next = scheduleNext(c)
			}
			select {
			case wake <- struct{}{}:
			default:
			}
			continue
		case <-tick:
			next = a.cfg.Load().nextScrape(time.Now())
			if busy {
				scheduleLog.info("skipped", "前一輪尚未完成，略過排程")
				continue
			}
			opts.report = a.defaultReport(ctx)
		}
		pending = scrapePrompt{}
		busy = true
		wg.Go(func() { done <- a.runScrape(ctx, opts) == nil })
	}
}
