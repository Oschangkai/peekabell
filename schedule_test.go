package main

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Oschangkai/peekabell/internal/nest"
	"github.com/Oschangkai/peekabell/internal/search"
)

func TestSecretFiles(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, key := range []string{"TELEGRAM_BOT_TOKEN", "TELEGRAM_ALLOWED_USER_ID"} {
		t.Setenv(key, "inline")
		t.Setenv(key+"_FILE", key)
		if _, err := secret(key); err == nil {
			t.Fatal("unreadable secret file must not silently fall back")
		}
		must(t, os.WriteFile(key, []byte("from-file\n"), 0600))
		value, err := secret(key)
		must(t, err)
		if value != "from-file" {
			t.Fatal("file must take precedence")
		}
	}
}

func TestSchedule(t *testing.T) {
	a := setup(t)
	c := a.cfg.Load()
	if c.Schedule != search.DefaultSchedule {
		t.Fatal("example does not use default interval")
	}
	now := time.Date(2026, 12, 21, 10, 29, 17, 0, c.Zone)
	if c.NextScrape(now) != now.Add(30*time.Minute) {
		t.Fatal("unexpected startup delay")
	}
	raw := strings.Replace(string(c.Raw), "schedule: \"@every 30m\"\n", "", 1)
	cfg, e := search.Parse([]byte(raw))
	must(t, e)
	if !cfg.NextScrape(now).IsZero() {
		t.Fatal("unbound schedule")
	}
	cfg.Telegram.Chat = 17
	if cfg.NextScrape(now) != now.Add(30*time.Minute) {
		t.Fatal("missing default")
	}
	cfg, e = search.Parse([]byte(strings.Replace(string(c.Raw), search.DefaultSchedule, "0 12 * * *", 1)))
	must(t, e)
	cfg.Telegram.Chat = 17
	if got := cfg.NextScrape(now); got.Hour() != 12 || got.Minute() != 0 {
		t.Fatal(got)
	}
}

func TestScrapeTiming(t *testing.T) {
	for _, name := range []string{"scheduled", "manual", "startup", "cooldown", "unbound"} {
		manual := name == "manual"
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				a := setup(t)
				a.admins[18] = true
				c := a.cfg.Load()
				c.ScrapeOnStartup = name == "startup" || name == "unbound" || name == "cooldown"
				if name == "unbound" {
					c.Telegram.Chat = 0
				}
				if name == "cooldown" {
					_, err := a.db.Exec("UPDATE throttle SET round_at=?", time.Now().Add(time.Minute).UnixMilli())
					must(t, err)
				}
				var calls atomic.Int32
				a.source = nest.Client{DB: a.db, Base: "https://invalid.test", BFF: "https://invalid.test/list", HTTP: fake(func(r *http.Request) (int, string) {
					calls.Add(1)
					return 200, `{"data":{"total":"0","items":[]}}`
				})}
				incoming := make(chan string, 1)
				var messages []string
				a.bot = bot{"https://invalid.test/", fake(func(r *http.Request) (int, string) {
					if r.URL.Path != "/getUpdates" {
						if r.URL.Path == "/sendMessage" || r.URL.Path == "/editMessageText" {
							body, err := io.ReadAll(r.Body)
							must(t, err)
							messages = append(messages, r.URL.Path+string(body))
						}
						return 200, `{"ok":true,"result":{"message_id":1}}`
					}
					select {
					case body := <-incoming:
						return 200, body
					case <-r.Context().Done():
						return 200, `{"ok":true,"result":[]}`
					}
				})}
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				done := make(chan error, 1)
				go func() { done <- a.serve(ctx) }()
				synctest.Wait()
				if c.ScrapeOnStartup {
					want := int32(0)
					if name == "startup" {
						want = 1
					}
					if calls.Load() != want {
						t.Fatalf("startup calls %d want %d", calls.Load(), want)
					}
					time.Sleep(30 * time.Minute)
					synctest.Wait()
					if name != "unbound" {
						want++
					}
					if calls.Load() != want {
						t.Fatalf("total calls %d want %d", calls.Load(), want)
					}
					cancel()
					must(t, <-done)
					return
				}
				if calls.Load() != 0 {
					t.Fatal("scraped on startup")
				}
				time.Sleep(time.Minute)
				incoming <- `{"ok":true,"result":[{"update_id":1,"message":{"chat":{"id":-22},"from":{"id":19},"text":"/scrape"}}]}`
				synctest.Wait()
				if calls.Load() != 0 {
					t.Fatal("unauthorized scrape")
				}
				if manual {
					incoming <- `{"ok":true,"result":[{"update_id":2,"message":{"chat":{"id":-22},"from":{"id":17},"text":"/scrape"}}]}`
				} else {
					time.Sleep(29*time.Minute - time.Second)
					synctest.Wait()
					if calls.Load() != 0 {
						t.Fatal("early scrape")
					}
					time.Sleep(time.Second)
				}
				synctest.Wait()
				if calls.Load() != 1 {
					t.Fatalf("got %d scrapes", calls.Load())
				}
				if manual {
					time.Sleep(time.Minute)
					messages = nil
					command := func() {
						incoming <- `{"ok":true,"result":[{"update_id":3,"message":{"chat":{"id":-22},"from":{"id":17},"text":"/scrape"}}]}`
						synctest.Wait()
						if len(messages) != 1 || !strings.Contains(messages[0], "scrape_now") || !strings.Contains(messages[0], "scrape_cancel") || calls.Load() != 1 {
							t.Fatal(messages)
						}
					}
					click := func(user int, action string) {
						incoming <- fmt.Sprintf(`{"ok":true,"result":[{"update_id":4,"callback_query":{"id":"cb","from":{"id":%d},"data":"%s","message":{"chat":{"id":-22},"message_id":1}}}]}`, user, action)
						synctest.Wait()
					}
					command()
					click(19, "scrape_now")
					click(17, "scrape_cancel")
					if calls.Load() != 1 || len(messages) != 2 || !strings.Contains(messages[1], "已取消") {
						t.Fatal(messages)
					}
					messages = nil
					command()
					click(18, "scrape_now")
					click(18, "scrape_now")
					if calls.Load() != 2 || len(messages) < 4 || !strings.Contains(messages[len(messages)-1], "爬取完成") {
						t.Fatal(messages)
					}
					for _, edit := range messages[1:] {
						if !strings.HasPrefix(edit, "/editMessageText") || !strings.Contains(edit, `"message_id":1`) {
							t.Fatal(edit)
						}
					}

				}
				before := calls.Load()
				time.Sleep(30*time.Minute - time.Second)
				synctest.Wait()
				if calls.Load() != before {
					t.Fatal("duplicate scrape")
				}
				time.Sleep(time.Second)
				synctest.Wait()
				if calls.Load() != before+1 {
					t.Fatal("missed next scrape")
				}
				cancel()
				must(t, <-done)
			})
		})
	}
}

func TestStatsRename(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	must(t, err)
	defer db.Close()
	_, err = db.Exec("CREATE TABLE daily_stats(local_date TEXT PRIMARY KEY,crawled INTEGER,filtered INTEGER,delivered INTEGER); INSERT INTO daily_stats VALUES('2026-12-21',42,2,3)")
	must(t, err)
	must(t, initialize(db))
	must(t, initialize(db))
	check(t, &app{db: db}, "SELECT scraped FROM daily_stats", 42)
	check(t, &app{db: db}, "SELECT initial_complete FROM scan_state", 1)
}

func TestScrapeOverride(t *testing.T) {
	a := setup(t)
	var calls int
	a.source = nest.Client{DB: a.db, BFF: "https://invalid.test/list", HTTP: fake(func(*http.Request) (int, string) {
		calls++
		return 200, `{"data":{"total":0,"items":[]}}`
	})}
	now := time.Now()
	_, err := a.db.Exec("UPDATE throttle SET round_at=?", now.Add(time.Minute).UnixMilli())
	must(t, err)
	a.bot = bot{"https://invalid.test/", fake(func(*http.Request) (int, string) { return 200, `{"ok":true,"result":{"message_id":42}}` })}
	for _, opts := range []scrapeOptions{{manual: true}, {confirmed: true}, {manual: true, report: a.progressReporter(t.Context(), -22, 42)}} {
		if err := a.runScrape(t.Context(), opts); err == nil || !strings.Contains(err.Error(), "冷卻中") || calls != 0 {
			t.Fatal("unexpected override", err, calls)
		}
	}
	opts := scrapeOptions{manual: true, confirmed: true}
	must(t, a.runScrape(t.Context(), opts))
	must(t, a.source.Pause(time.Hour))
	limit, err := a.source.Cooldown(time.Now())
	must(t, err)
	if limit.CanConfirm || a.runScrape(t.Context(), opts) == nil || calls != 1 {
		t.Fatal("backoff bypassed", calls)
	}
}
