package main

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Oschangkai/peekabell/internal/nest"
	"github.com/Oschangkai/peekabell/internal/search"
	"github.com/Oschangkai/peekabell/internal/store"
)

func TestInterruptedStats(t *testing.T) {
	seed := setup(t)
	cfg := seed.cfg.Load()
	cfg.NotifyOnFirstScan = false
	path := filepath.Join(t.TempDir(), "test.db")
	open := func() *app {
		db, err := sql.Open("sqlite", path)
		must(t, err)
		t.Cleanup(func() { db.Close() })
		must(t, store.Initialize(db))
		a := &app{db: db, start: time.Now()}
		a.cfg.Store(cfg)
		a.source = nest.Client{DB: db, BFF: "https://invalid.test/list", Base: "https://invalid.test"}
		return a
	}
	a := open()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	a.source.HTTP = fake(func(r *http.Request) (int, string) {
		_, err := a.db.Exec("UPDATE throttle SET next_at=0")
		must(t, err)
		if r.URL.Query().Get("firstRow") == "0" {
			return 200, `{"data":{"total":31,"items":[{"id":1,"price":10000},{"id":1,"price":10000}]}}`
		}
		info := a.info(cfg)
		for _, s := range []string{"第 1/2 頁", "本次排程 爬取 1", "今日累計 爬取 1", "啟動後累計 爬取 1", "歷史總計 爬取 1"} {
			if !strings.Contains(info, s) {
				t.Errorf("missing %s in %s", s, info)
			}
		}
		cancel()
		return 200, `{"data":{"total":31,"items":[{"id":1},{"id":2,"price":25000}]}}`
	})
	if !errors.Is(a.runScrape(ctx, scrapeOptions{}), context.Canceled) {
		t.Fatal("expected interrupted run")
	}
	check(t, a, "SELECT sum(scraped) FROM daily_stats", 2)
	check(t, a, "SELECT count(*) FROM notifications", 0)
	must(t, a.db.Close())

	a = open()
	check(t, a, "SELECT initial_complete FROM scan_state", 0)
	info := a.info(cfg)
	for _, s := range []string{"本次排程 爬取 0", "今日累計 爬取 2", "啟動後累計 爬取 0", "歷史總計 爬取 2"} {
		if !strings.Contains(info, s) {
			t.Fatal(info)
		}
	}
	_, err := a.db.Exec("UPDATE throttle SET round_at=0,next_at=0")
	must(t, err)
	a.source.HTTP = fake(func(r *http.Request) (int, string) {
		_, err := a.db.Exec("UPDATE throttle SET next_at=0")
		must(t, err)
		if r.URL.Path == "/list" {
			return 200, `{"data":{"total":2,"items":[{"id":1,"price":10000},{"id":2,"price":25000}]}}`
		}
		if !strings.Contains(a.info(cfg), "手動爬取中") {
			t.Error("missing manual run progress")
		}
		return 200, fixture
	})
	must(t, a.runScrape(t.Context(), scrapeOptions{manual: true}))
	check(t, a, "SELECT listing_id FROM baseline_ids", 2)
	check(t, a, "SELECT count(*) FROM notifications", 0)
	info = a.info(cfg)
	for _, s := range []string{"本次排程 爬取 0", "啟動後累計 爬取 2，過濾 1", "歷史總計 爬取 4，過濾 1"} {
		if !strings.Contains(info, s) {
			t.Fatal(info)
		}
	}
}

func TestFailedPageStats(t *testing.T) {
	a := setup(t)
	a.source = nest.Client{DB: a.db, BFF: "https://invalid.test/list", HTTP: fake(func(r *http.Request) (int, string) {
		_, err := a.db.Exec("UPDATE throttle SET next_at=0")
		must(t, err)
		if r.URL.Query().Get("firstRow") == "0" {
			return 200, `{"data":{"total":31,"items":[{"id":1,"price":10000}]}}`
		}
		return 429, ""
	})}
	if !errors.Is(a.runScrape(t.Context(), scrapeOptions{manual: true}), nest.ErrStopped) {
		t.Fatal("expected rate limit")
	}
	check(t, a, "SELECT sum(filtered) FROM daily_stats", 1)
	must(t, store.Initialize(a.db))
	check(t, a, "SELECT initial_complete FROM scan_state", 0)
	check(t, a, "SELECT sum(scraped) FROM daily_stats", 1)
	check(t, a, "SELECT sum(filtered) FROM daily_stats", 1)
	check(t, a, "SELECT count(*) FROM notifications", 0)
}

func TestEmptyFirstScan(t *testing.T) {
	a := setup(t)
	cfg := a.cfg.Load()
	cfg.NotifyOnFirstScan = false
	n := nest.Client{DB: a.db, BFF: "https://invalid.test/list", HTTP: fake(func(*http.Request) (int, string) {
		return 200, `{"data":{"total":0,"items":[]}}`
	})}
	_, err := (scanRun{Client: n}).scan(t.Context(), cfg, "empty", func(string) {})
	must(t, err)
	check(t, a, "SELECT initial_complete FROM scan_state", 1)
	check(t, a, "SELECT sum(scraped) FROM daily_stats", 0)
	must(t, store.Finish(a.db, cfg, "next", map[string]search.Matches{"7": {}}))
	check(t, a, "SELECT listing_id FROM notifications", 7)
}

func TestStatsRollback(t *testing.T) {
	a := setup(t)
	_, err := a.db.Exec(`CREATE TRIGGER fail_save BEFORE INSERT ON listings
 BEGIN SELECT RAISE(ABORT, 'save failed'); END`)
	must(t, err)
	if err := store.Save(a.db, search.Listing{ID: "7", Seen: 1}, "2026-12-21"); err == nil {
		t.Fatal("expected save failure")
	}
	check(t, a, "SELECT count(*) FROM daily_stats", 0)
	check(t, a, "SELECT count(*) FROM listings", 0)
}

func TestListingQueries(t *testing.T) {
	a := setup(t)
	for i, rent := range []int{25000, 23000} {
		must(t, store.Save(a.db, search.Listing{ID: "7", Title: "test", Seen: int64(i + 1), Rent: rent}, ""))
	}
	must(t, store.SetFavorite(a.db, "7", true))
	must(t, store.SetFavorite(a.db, "7", true))
	entries, err := store.GetFavorites(a.db, 0, 10)
	must(t, err)
	if len(entries) != 1 || entries[0].ID != "7" || entries[0].Title != "test" {
		t.Fatal(entries)
	}
	history, err := store.GetRentHistory(a.db, "7", 0, 1)
	must(t, err)
	if len(history) != 1 || history[0].Rent != 23000 || history[0].Diff == nil || *history[0].Diff != -2000 {
		t.Fatal(history)
	}
	must(t, store.SetFavorite(a.db, "7", false))
	entries, err = store.GetFavorites(a.db, 0, 10)
	must(t, err)
	if len(entries) != 0 {
		t.Fatal(entries)
	}
}
