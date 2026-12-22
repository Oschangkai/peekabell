package main

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Oschangkai/peekabell/internal/nest"
	"github.com/Oschangkai/peekabell/internal/telegram"
)

func TestGroupCommands(t *testing.T) {
	a := setup(t)
	for _, text := range []string{"/explain@ExampleBot 123", "/explain", "/bind", "/ping", "/id", "/info", "/config", "/verbose", "/favorite", "/ping@ExampleBot", "/info@ExampleBot", "/start", "/menu", "/ai", "/crawl", "/pending", "/update_regions"} {
		t.Run(text, func(t *testing.T) {
			var u telegram.Update
			must(t, json.Unmarshal([]byte(`{"update_id":44,"message":{"message_id":543,"from":{"id":17},"chat":{"id":-22,"type":"supergroup"},"text":"`+text+`"}}`), &u))
			var calls int
			a.bot = telegram.Bot{URL: "https://invalid.test/", HTTP: fake(func(r *http.Request) (int, string) {
				calls++
				var p struct {
					Chat int64 `json:"chat_id"`
					Text string
				}
				must(t, json.NewDecoder(r.Body).Decode(&p))
				if r.URL.Path != "/sendMessage" || p.Chat != -22 || p.Text == "" {
					t.Error("invalid reply")
				}
				return 200, `{"ok":true,"result":{"message_id":1}}`
			})}
			a.handle(t.Context(), u)
			if calls != 1 {
				t.Errorf("got %d replies", calls)
			}
		})
	}
}

func TestCommandRegistration(t *testing.T) {
	for _, admin := range []int64{0, 17} {
		a := setup(t)
		a.admins = nil
		if admin > 0 {
			a.admins = map[int64]bool{admin: true}
		}
		scopes := map[string][]string{}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		a.bot = telegram.Bot{URL: "https://invalid.test/", HTTP: fake(func(r *http.Request) (int, string) {
			if r.URL.Path == "/getUpdates" {
				cancel()
				return 200, `{"ok":true,"result":[]}`
			}
			if r.URL.Path == "/setMyCommands" {
				var p struct {
					Commands []struct{ Command, Description string }
					Scope    struct{ Type string }
				}
				if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
					t.Error(err)
				}
				for _, v := range p.Commands {
					if v.Description == "" {
						t.Error("missing description")
					}
					scopes[p.Scope.Type] = append(scopes[p.Scope.Type], v.Command)
				}
			}
			return 200, `{"ok":true,"result":true}`
		})}
		must(t, a.serve(ctx))
		want := []string{"id"}
		if admin > 0 {
			want = []string{"bind", "config", "explain", "favorite", "id", "info", "ping", "scrape", "start", "verbose"}
		}
		for _, scope := range []string{"default", "all_group_chats"} {
			got := scopes[scope]
			slices.Sort(got)
			if !slices.Equal(got, want) {
				t.Errorf("admin=%t %s got %v want %v", admin > 0, scope, got, want)
			}
		}
	}
}

func TestManualScrapeProgress(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a := setup(t)
		c := a.cfg.Load()
		c.Verbose = false
		var requests int
		var previous time.Time
		gaps := map[time.Duration]bool{}
		a.source = nest.Client{DB: a.db, Base: "https://invalid.test", BFF: "https://invalid.test/list", HTTP: fake(func(r *http.Request) (int, string) {
			if !previous.IsZero() {
				gap := time.Since(previous)
				if gap < 2*time.Second || gap > 13*time.Second || gap%time.Second != 0 {
					t.Fatalf("unexpected request gap %s", gap)
				}
				gaps[gap] = true
			}
			previous = time.Now()
			requests++
			if r.URL.Path != "/list" {
				return 200, fixture
			}
			offset, e := strconv.Atoi(r.URL.Query().Get("firstRow"))
			must(t, e)
			var items []telegram.Fields
			for i := offset; i < min(offset+30, 190); i++ {
				rent := 24000
				if i == 189 {
					rent = 10000
				}
				items = append(items, telegram.Fields{"id": i + 1, "price": rent})
			}
			return 200, encode(telegram.Fields{"data": telegram.Fields{"total": "190", "items": items}})
		})}
		var replies []string
		a.bot = telegram.Bot{URL: "https://invalid.test/", HTTP: fake(func(r *http.Request) (int, string) {
			var p struct {
				Chat    int64 `json:"chat_id"`
				Message int64 `json:"message_id"`
				Text    string
			}
			must(t, json.NewDecoder(r.Body).Decode(&p))
			if p.Chat != 51 {
				t.Fatal("progress went to the wrong chat")
			}
			if len(replies) == 0 {
				if r.URL.Path != "/sendMessage" {
					t.Fatal("missing initial progress message")
				}
			} else if p.Message != 123 || r.URL.Path != "/editMessageText" {
				t.Fatal("progress must edit the initial message")
			}
			replies = append(replies, p.Text)
			return 200, `{"ok":true,"result":{"message_id":123}}`
		})}
		must(t, a.runScrape(t.Context(), scrapeOptions{manual: true, report: a.progressReporter(t.Context(), 51, 0)}))
		if requests != 7+189 {
			t.Fatal("unexpected Nest request count", requests)
		}
		if len(gaps) < 2 {
			t.Fatal("request interval stayed fixed", gaps)
		}
		stream := strings.Join(replies, "\n")
		if !strings.Contains(stream, "隨機間隔 2～13 秒") {
			t.Error("missing request interval range")
		}
		for _, want := range []string{"1/3｜取得清單", "2/3｜比對詳情", "3/3｜爬取完成", "第 1/7 頁，剩餘 6 頁", "第 7/7 頁，剩餘 0 頁", "去重後 190 筆", "比對進度", "目前符合", "詳情讀取"} {
			if !strings.Contains(stream, want) {
				t.Errorf("missing %s", want)
			}
		}
		last := replies[len(replies)-1]
		if !strings.Contains(last, "符合 189 筆，過濾 1 筆") || !strings.Contains(last, "新增通知 189 則") {
			t.Fatal(last)
		}
	})
}

func TestMultipleAdmins(t *testing.T) {
	for _, raw := range []string{"0", "17,-5", "17\nabc", "17,,18", "9223372036854775808"} {
		if ids, err := parseAdmins(raw); err == nil || len(ids) != 0 {
			t.Fatalf("accepted %q", raw)
		}
	}
	for raw, n := range map[string]int{"": 0, "17": 1, "17, 18": 2, "17\r\n18\n17": 2} {
		ids, err := parseAdmins(raw)
		must(t, err)
		if len(ids) != n {
			t.Fatal(ids)
		}
	}
	a := setup(t)
	var err error
	a.admins, err = parseAdmins("17, 18\n17")
	must(t, err)
	sent := map[int64]int{}
	a.bot = telegram.Bot{URL: "https://invalid.test/", HTTP: fake(func(r *http.Request) (int, string) {
		if r.URL.Path == "/answerCallbackQuery" {
			return 200, `{"ok":true,"result":true}`
		}
		var p struct {
			Chat int64 `json:"chat_id"`
		}
		must(t, json.NewDecoder(r.Body).Decode(&p))
		sent[p.Chat]++
		if len(sent) == 1 && p.Chat > 0 {
			return 403, `{"ok":false}`
		}
		return 200, `{"ok":true,"result":{"message_id":1}}`
	})}
	a.alertAdmins(t.Context(), "test")
	if sent[17] != 1 || sent[18] != 1 || len(sent) != 2 {
		t.Fatal(sent)
	}
	var u telegram.Update
	u.Message.Chat.ID = -22
	u.Message.Text = "/ping"
	for _, id := range []int64{17, 18, 19} {
		u.Message.From.ID = id
		a.handle(t.Context(), u)
	}
	if sent[-22] != 2 {
		t.Fatal(sent)
	}
	var cb telegram.Update
	cb.Callback.ID = "1"
	cb.Callback.Message.Chat.ID = -22
	cb.Callback.Message.ID = 1
	cb.Callback.Data = "schedule"
	cb.Callback.From.ID = 18
	a.handle(t.Context(), cb)
	u.Message.From.ID = 17
	u.Message.Text = "invalid schedule"
	a.handle(t.Context(), u)
	if sent[-22] != 3 || a.waiting[18] != -22 {
		t.Fatal("schedule input shared between admins")
	}
}
