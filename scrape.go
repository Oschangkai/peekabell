package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/Oschangkai/peekabell/internal/search"
)

const progressInterval = 10 * time.Second

func requestGap() time.Duration {
	seconds := search.MinGapSeconds + rand.IntN(search.MaxGapSeconds-search.MinGapSeconds+1)
	return time.Duration(seconds) * time.Second
}

type nest struct {
	db        *sql.DB
	client    *http.Client
	base, bff string
	run       string
	onCounts  func(counts)
	confirmed bool
}

func wait(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}

var stopped = errors.New("Nest 已暫停請求")

func (n nest) get(ctx context.Context, target string, read func(io.Reader) error) error {
	for attempt := 0; attempt < 3; attempt++ {
		next, _, e := n.throttle()
		if e != nil {
			return errors.Join(stopped, e)
		}
		if e := wait(ctx, time.Until(time.UnixMilli(next))); e != nil {
			return e
		}
		req, e := http.NewRequestWithContext(ctx, "GET", target, nil)
		if e != nil {
			return e
		}
		if req.URL.RawQuery != "" {
			q := req.URL.Query()
			q.Set("timestamp", fmt.Sprint(time.Now().UnixMilli()))
			req.URL.RawQuery = q.Encode()
		}
		req.Header.Set("device", "pc")
		req.Header.Set("Origin", n.base)
		req.Header.Set("Referer", n.base+"/")
		req.Header.Set("User-Agent", "Peekabell/1.0")
		if e = n.pause(requestGap()); e != nil {
			return errors.Join(stopped, e)
		}
		res, e := n.client.Do(req)
		if e != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
		} else {
			code := res.StatusCode
			if code == 200 {
				err := read(io.LimitReader(res.Body, 8<<20))
				res.Body.Close()
				if err != nil {
					return errors.Join(stopped, n.pause(time.Hour), err)
				}
				return nil
			}
			res.Body.Close()
			if (code == 404 || code == 410) && res.Header.Get("Retry-After") == "" {
				return fmt.Errorf("HTTP %d", code)
			}
			if code < 500 || res.Header.Get("Retry-After") != "" {
				delay := time.Hour
				raw := res.Header.Get("Retry-After")
				if secs, e := strconv.Atoi(raw); e == nil {
					delay = max(delay, time.Duration(secs)*time.Second)
				} else if dt, e := http.ParseTime(raw); e == nil {
					delay = max(delay, time.Until(dt))
				}
				return errors.Join(stopped, fmt.Errorf("HTTP %d", code), n.pause(delay))
			}
		}
		scrapeLog.warn("request_failed", "Nest 暫時無法回應", "run", n.run, "attempt", attempt+1)
		if err := n.pause(time.Minute << attempt); err != nil {
			return err
		}
	}
	return errors.Join(stopped, n.pause(time.Hour))
}

type candidate struct {
	item     search.Listing
	branches []search.Branch
}

func (n nest) list(ctx context.Context, c *search.Config, report func(string)) (map[string]*candidate, error) {
	all := map[string]*candidate{}
	for i, query := range c.QueryOrder() {
		queryNo := i + 1
		branches := c.Plans[query]
		seen := map[string]bool{}
		for offset := 0; ; offset += search.PageSize {
			var items []search.Listing
			var total int
			target := n.bff + "?" + query + "&firstRow=" + strconv.Itoa(offset)
			err := n.get(ctx, target, func(r io.Reader) error {
				var err error
				items, total, err = page(r, n.base)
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
			delta := counts{Scraped: len(all) - before}
			if err := addStats(n.db, observed.In(c.Zone).Format(time.DateOnly), delta); err != nil {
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
			scrapeLog.info("page", "取得清單", "run", n.run, "query", queryNo, "queries", len(c.Plans), "page", pageNo, "pages", pages, "remaining", remaining, "total", total, "unique", len(all))
			report(fmt.Sprintf("清單查詢 %d/%d · 第 %d/%d 頁，剩餘 %d 頁\n本組共 %d 筆，累計去重後 %d 筆", queryNo, len(c.Plans), pageNo, pages, remaining, total, len(all)))
			if remaining == 0 {
				break
			}
		}
	}
	return all, nil
}

func mergeListing(l *search.Listing, old search.Listing) {
	l.Title = search.First(l.Title, old.Title)
	l.Region = search.First(l.Region, old.Region)
	l.Section = search.First(l.Section, old.Section)
	l.Layout = search.First(l.Layout, old.Layout)
	l.Kind = search.First(l.Kind, old.Kind)
	l.Area = search.First(l.Area, old.Area)
	l.Floor = search.First(l.Floor, old.Floor)
	l.Community = search.First(l.Community, old.Community)
	l.Updated = search.First(l.Updated, old.Updated)
	l.Views = search.First(l.Views, old.Views)
	l.Transit = search.First(l.Transit, old.Transit)
	l.Poster = search.First(l.Poster, old.Poster)
	l.Address = search.First(l.Address, old.Address)
	l.Building = search.First(l.Building, old.Building)
	if len(l.Tags) == 0 || (l.DetailAt == 0 && old.CompleteTags) {
		l.Tags = old.Tags
	}
	if l.DetailAt == 0 {
		l.Detail = old.Detail
		l.DetailAt = old.DetailAt
	}
	mergePhotos(l, old)
}

func (n nest) scan(ctx context.Context, c *search.Config, run string, report func(string)) (counts, error) {
	n.run = run // Value receiver keeps the ID local to this scan and its requests.
	var result counts
	if c.Telegram.Chat == 0 {
		return result, errors.New("請先 /bind")
	}
	if err := n.beginRound(c.Zone); err != nil {
		return result, err
	}
	if n.onCounts != nil {
		n.onCounts(counts{}) // Reset the scheduled counters once the run is accepted.
	}
	all, listErr := n.list(ctx, c, report)
	result.Scraped = len(all)
	if listErr == nil && len(all) > 0 {
		scrapeLog.info("list_complete", "清單完成，開始比對詳情", "run", run, "unique", len(all), "min_gap_seconds", search.MinGapSeconds, "max_gap_seconds", search.MaxGapSeconds)
		report(fmt.Sprintf("清單完成，去重後 %d 筆\n開始比對詳情，Nest 請求隨機間隔 %d～%d 秒", len(all), search.MinGapSeconds, search.MaxGapSeconds))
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
		old, err := load(n.db, id)
		if err != nil && err != sql.ErrNoRows {
			return result, err
		}
		names, ev := search.Evaluate(l, a.branches, "list")
		if len(names) > 0 && listErr == nil {
			stage := "list"
			// A delivered or baselined ID cannot trigger another notification.
			// Keep tracking its list price, but only refresh details for favorites.
			archived, err := archivedListing(n.db, id)
			if err != nil {
				return result, err
			}
			if archived || old.DetailAt > 0 && time.Since(time.UnixMilli(old.DetailAt)) < 24*time.Hour {
				cached++
				mergeListing(&l, old)
				if old.DetailAt > 0 {
					stage = "cache"
				}
			} else if halt == nil {
				err = n.get(ctx, l.URL, func(r io.Reader) error { return parseDetail(&l, r) })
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
					if errors.Is(err, stopped) {
						halt = err
					}
				}
			}
			names, ev = search.Evaluate(l, a.branches, stage)
		}
		ok := len(names) > 0
		l.Evaluation = ev
		mergeListing(&l, old)
		filteredOn := ""
		if !ok {
			filteredOn = time.Now().In(c.Zone).Format(time.DateOnly)
		}
		if err = save(n.db, l, filteredOn); err != nil {
			return result, err
		}
		if ok {
			matched[id] = names
		} else {
			result.Filtered++
			if n.onCounts != nil {
				n.onCounts(counts{Filtered: 1})
			}
		}
		processed := len(matched) + result.Filtered
		if listErr == nil && processed < len(all) && time.Since(lastUpdate) >= progressInterval {
			scrapeLog.info("progress", "比對詳情", "run", run, "processed", processed, "total", len(all), "remaining", len(all)-processed, "matched", len(matched), "filtered", result.Filtered, "fetched", fetched, "cached", cached, "failed", failed)
			report(fmt.Sprintf("比對進度 %d/%d 筆，剩餘 %d 筆\n目前符合 %d 筆，過濾 %d 筆\n詳情讀取 %d 筆，沿用舊資料 %d 筆，失敗 %d 筆", processed, len(all), len(all)-processed, len(matched), result.Filtered, fetched, cached, failed))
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
	if err := finish(n.db, c, run, matched); err != nil {
		return result, err
	}
	return result, nil
}

func endpoint(s string) bool {
	u, e := url.Parse(s)
	return e == nil && u.Scheme == "https" && u.Host != "" && u.User == nil && u.RawQuery == ""
}
