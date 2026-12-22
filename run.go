package main

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/Oschangkai/peekabell/internal/store"
)

type scrapeOptions struct {
	manual, confirmed bool
	report            func(run, text string)
}

func (a *app) runScrape(ctx context.Context, opts scrapeOptions) error {
	c := a.cfg.Load()
	manual := opts.manual
	start := time.Now()
	run := strconv.FormatInt(start.UnixNano(), 10)
	scrapeLog.info("started", "開始爬取", "run", run, "manual", manual, "queries", len(c.Plans))
	report := func(text string) {
		a.mu.Lock()
		a.progress = text
		a.manual = manual
		a.mu.Unlock()
		if opts.report != nil {
			opts.report(run, text)
		}
	}
	defer func() { a.mu.Lock(); a.progress = ""; a.mu.Unlock() }()
	report(fmt.Sprintf("●○○ 1/3｜取得清單\n開始爬取，共 %d 組查詢", len(c.Plans)))
	source := scanRun{Client: a.source}
	source.Warn = scrapeLog.warn
	source.Confirmed = manual && opts.confirmed
	source.onCounts = func(delta store.Counts) {
		a.mu.Lock()
		defer a.mu.Unlock()
		a.total.Scraped += delta.Scraped
		a.total.Filtered += delta.Filtered
		if !manual {
			if a.run != run {
				a.run = run
				a.last = store.Counts{}
			}
			a.last.Scraped += delta.Scraped
			a.last.Filtered += delta.Filtered
		}
	}
	result, err := source.scan(ctx, c, run, report)
	if err != nil {
		scrapeLog.warn("failed", "爬取未完成", "run", run, "error", err)
		report("本輪未完成：" + err.Error())
		return err
	}
	queued, err := store.NotificationCount(a.db, run)
	text := fmt.Sprintf("●●● 3/3｜爬取完成 · %s\n共 %d 筆\n符合 %d 筆，過濾 %d 筆", time.Since(start).Round(time.Second), result.Scraped, result.Scraped-result.Filtered, result.Filtered)
	if err == nil {
		text += fmt.Sprintf("\n新增通知 %d 則", queued)
	} else {
		queued = -1
		dbLog.warn("queue_count_failed", "讀取通知筆數失敗", "run", run, "error", err)
	}
	scrapeLog.info("completed", "爬取完成", "run", run, "scraped", result.Scraped, "matched", result.Scraped-result.Filtered, "filtered", result.Filtered, "queued", queued, "elapsed", time.Since(start).Round(time.Millisecond))
	report(text)
	if err := store.Cleanup(a.db, time.Now()); err != nil {
		dbLog.warn("cleanup_failed", "清理過期物件失敗", "run", run, "error", err)
		return err
	}
	return nil
}
