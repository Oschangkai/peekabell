package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"strconv"
	"time"

	"github.com/Oschangkai/peekabell/internal/nest"
	"github.com/Oschangkai/peekabell/internal/search"
	"github.com/Oschangkai/peekabell/internal/store"
)

const progressInterval = 10 * time.Second

type scanRun struct {
	nest.Client
	onCounts func(store.Counts)
}

type candidate struct {
	item     search.Listing
	branches []search.Branch
}

func (n scanRun) list(ctx context.Context, c *search.Config, report func(string)) (map[string]*candidate, error) {
	all := map[string]*candidate{}
	for i, query := range c.QueryOrder() {
		queryNo := i + 1
		branches := c.Plans[query]
		seen := map[string]bool{}
		for offset := 0; ; offset += search.PageSize {
			var items []search.Listing
			var total int
			target := n.BFF + "?" + query + "&firstRow=" + strconv.Itoa(offset)
			err := n.Get(ctx, target, func(r io.Reader) error {
				var err error
				items, total, err = nest.Page(r, n.Base)
				if err == nil && offset == 0 && total > 0 && len(items) == 0 {
					return errors.New("清單筆數不符")
				}
				return err
			})
			if err != nil {
				return all, err
			}
			size := len(seen)
			before := len(all)
			observed := time.Now()
			for _, l := range items {
				if seen[l.ID] {
					continue
				}
				seen[l.ID] = true
				if all[l.ID] == nil {
					l.Seen = observed.UnixMilli()
					all[l.ID] = &candidate{item: l}
				}
				a := all[l.ID]
				a.branches = append(a.branches, branches...)
			}
			delta := store.Counts{Scraped: len(all) - before}
			if err := store.AddStats(n.DB, observed.In(c.Zone).Format(time.DateOnly), delta); err != nil {
				return nil, err
			}
			if n.onCounts != nil {
				n.onCounts(delta)
			}
			pageNo := offset/search.PageSize + 1
			pages := max(pageNo, (total+search.PageSize-1)/search.PageSize)
			remaining := pages - pageNo
			if len(seen) == size || offset+len(items) >= total {
				remaining = 0
			}
			scrapeLog.info("page", "取得清單", "run", n.Run, "query", queryNo, "queries", len(c.Plans), "page", pageNo, "pages", pages, "remaining", remaining, "total", total, "unique", len(all))
			report(fmt.Sprintf("●○○ 1/3｜取得清單\n查詢 %d/%d · 第 %d/%d 頁，剩餘 %d 頁\n本組共 %d 筆，累計去重後 %d 筆", queryNo, len(c.Plans), pageNo, pages, remaining, total, len(all)))
			if remaining == 0 {
				break
			}
		}
	}
	return all, nil
}

func (n scanRun) scan(ctx context.Context, c *search.Config, run string, report func(string)) (store.Counts, error) {
	n.Run = run // Value receiver keeps the ID local to this scan and its requests.
	var result store.Counts
	if c.Telegram.Chat == 0 {
		return result, errors.New("請先 /bind")
	}
	if err := n.BeginRound(c.Zone); err != nil {
		return result, err
	}
	if n.onCounts != nil {
		n.onCounts(store.Counts{}) // Reset the scheduled counters once the run is accepted.
	}
	all, listErr := n.list(ctx, c, report)
	result.Scraped = len(all)
	if listErr == nil && len(all) > 0 {
		scrapeLog.info("list_complete", "清單完成，開始比對詳情", "run", run, "unique", len(all), "min_gap_seconds", search.MinGapSeconds, "max_gap_seconds", search.MaxGapSeconds)
		report(fmt.Sprintf("●●○ 2/3｜比對詳情\n清單去重後 %d 筆\n請求隨機間隔 %d～%d 秒", len(all), search.MinGapSeconds, search.MaxGapSeconds))
	}
	lastUpdate := time.Now()
	var fetched, cached, failed int
	matched := map[string]search.Matches{}
	var halt error
	for id, a := range all {
		if ctx.Err() != nil {
			return result, ctx.Err()
		}
		l := a.item
		old, err := store.Load(n.DB, id)
		if err != nil && err != sql.ErrNoRows {
			return result, err
		}
		names, ev := search.Evaluate(l, a.branches, "list")
		if len(names) > 0 && listErr == nil {
			stage := "list"
			// A delivered or baselined ID cannot trigger another notification.
			// Keep tracking its list price, but only refresh details for favorites.
			archived, err := store.ArchivedListing(n.DB, id)
			if err != nil {
				return result, err
			}
			if archived || old.DetailAt > 0 && time.Since(time.UnixMilli(old.DetailAt)) < 24*time.Hour {
				cached++
				nest.MergeListing(&l, old)
				if old.DetailAt > 0 {
					stage = "cache"
				}
			} else if halt == nil {
				err = n.Get(ctx, l.URL, func(r io.Reader) error { return nest.ParseDetail(&l, r) })
				if err == nil {
					fetched++
					stage = "detail"
					l.DetailAt = time.Now().UnixMilli()
				} else {
					if ctx.Err() != nil {
						return result, ctx.Err()
					}
					failed++
					scrapeLog.warn("detail_failed", "詳情無法讀取", "run", run, "listing", id, "error", err)
					if errors.Is(err, nest.ErrStopped) {
						halt = err
					}
				}
			}
			names, ev = search.Evaluate(l, a.branches, stage)
		}
		ok := len(names) > 0
		l.Evaluation = ev
		nest.MergeListing(&l, old)
		filteredOn := ""
		if !ok {
			filteredOn = time.Now().In(c.Zone).Format(time.DateOnly)
		}
		if err = store.Save(n.DB, l, filteredOn); err != nil {
			return result, err
		}
		if ok {
			matched[id] = names
		} else {
			result.Filtered++
			if n.onCounts != nil {
				n.onCounts(store.Counts{Filtered: 1})
			}
		}
		processed := len(matched) + result.Filtered
		if listErr == nil && processed < len(all) && time.Since(lastUpdate) >= progressInterval {
			scrapeLog.info("progress", "比對詳情", "run", run, "processed", processed, "total", len(all), "remaining", len(all)-processed, "matched", len(matched), "filtered", result.Filtered, "fetched", fetched, "cached", cached, "failed", failed)
			report(fmt.Sprintf("●●○ 2/3｜比對詳情\n比對進度 %d/%d 筆，剩餘 %d 筆\n目前符合 %d 筆，過濾 %d 筆\n詳情讀取 %d · 快取 %d · 失敗 %d", processed, len(all), len(all)-processed, len(matched), result.Filtered, fetched, cached, failed))
			lastUpdate = time.Now()
		}
	}
	if listErr != nil {
		return result, listErr
	}
	if halt != nil {
		scrapeLog.warn("list_fallback", "改用清單資料", "run", run, "error", halt)
	}
	if ctx.Err() != nil {
		return result, ctx.Err()
	}
	if err := store.Finish(n.DB, c, run, matched); err != nil {
		return result, err
	}
	return result, nil
}
