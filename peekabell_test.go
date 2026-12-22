package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Oschangkai/peekabell/internal/nest"
	"github.com/Oschangkai/peekabell/internal/search"
	"github.com/Oschangkai/peekabell/internal/store"
	"github.com/Oschangkai/peekabell/internal/telegram"
)

func must(t *testing.T, e error) {
	t.Helper()
	if e != nil {
		t.Fatal(e)
	}
}

func setup(t *testing.T) *app {
	t.Helper()

	b, e := os.ReadFile("config.example.yaml")
	must(t, e)
	c, e := search.Parse(b)
	must(t, e)
	c.Telegram.Chat = -22
	db, e := sql.Open("sqlite", ":memory:")
	must(t, e)
	t.Cleanup(func() { db.Close() })
	must(t, store.Initialize(db))
	a := &app{db: db, admins: map[int64]bool{17: true}}
	a.cfg.Store(c)
	return a
}

func check(t *testing.T, a *app, query string, want any) {
	t.Helper()
	var v any
	must(t, a.db.QueryRow(query).Scan(&v))
	if fmt.Sprint(v) != fmt.Sprint(want) {
		t.Fatalf("%s got %v want %v", query, v, want)
	}
}

func TestConfig(t *testing.T) {
	a := setup(t)
	c := a.cfg.Load()
	if code, ok := search.OptionCode("shopping", "8", "中科台中園區"); !ok || code != "22316,22317" {
		t.Fatal(code)
	}
	for _, pair := range [][2]string{{"板橋區", "大安區"}, {"max: 3", "max: 2"}, {"[家庭]", "[missing]"}, {"verbose: false", "verbose: \"false\""}, {"verbose: false", "verbose: false\nverbose: true"}, {"schedule:", "oops:"}, {"Asia/Taipei", "X/Y"}, {"@every 30m", "0 0"}, {"notify_on_first_scan: true", "notify_on_first_scan: never"}, {"scrape_on_startup: false", "scrape_on_startup: never"}} {
		b := strings.Replace(string(c.Raw), pair[0], pair[1], 1)
		if _, e := search.Parse([]byte(b)); e == nil {
			t.Errorf("accepted %v", pair)
		}
	}
	for _, v := range []struct {
		s   string
		n   int
		key string
	}{
		{"sections: [板橋區,新莊區,土城區,三重區,中和區,新店區]", 2, "sectionid="},
		{"mrt: {line: 板南線, code: [板橋]}", 1, "mrtcoods=4274"},
		{"business: 中科台中園區", 2, "busness="},
	} {
		b := strings.Replace(string(c.Raw), "sections: [板橋區]", v.s, 1)
		if v.n == 2 && strings.HasPrefix(v.s, "business") {
			b = strings.Replace(b, "新北市", "台中市", 1)
		}
		cfg, e := search.Parse([]byte(b))
		must(t, e)
		if len(cfg.Plans) != v.n {
			t.Fatal(cfg.Plans)
		}
		for q := range cfg.Plans {
			if !strings.Contains(q, v.key) {
				t.Fatal(q)
			}
		}
	}
}

func TestChange(t *testing.T) {
	a := setup(t)
	t.Chdir(t.TempDir())
	must(t, os.WriteFile("config.yaml", a.cfg.Load().Raw, 0600))
	loaded, loadErr := search.LoadConfig()
	must(t, loadErr)
	a.cfg.Store(loaded)
	c, e := a.cfg.Load().Change("telegram.chat_id", int64(-55))
	must(t, e)
	if c.Telegram.Chat != -55 || !strings.Contains(string(c.Raw), "# /bind") {
		t.Fatal(string(c.Raw))
	}
	_, e = a.cfg.Load().Change("verbose", true)
	if e == nil {
		t.Fatal("overwrote changes")
	}
}

const fixture = `<section class="info-board"><h1>測試</h1><div class="pattern"><span>3房2廳1衛</span><span>25.5坪</span><span>4F/4F</span></div></section>
<div class="facility"><dl><dd>冰箱</dd></dl><dl class="del"><dd>電視</dd></dl></div>
<div class="service"><div class="desc-item"><span class="desc-label">最短租期</span><span class="desc-value">半年</span></div></div>
<script>window.__NUXT__=(function(a,b,c){return {positionRound:{lat:b,lng:c}}}("x,y",25.01,121.11));</script>`

func TestDetail(t *testing.T) {
	var l search.Listing
	must(t, nest.ParseDetail(&l, strings.NewReader(fixture)))
	if l.Lat != 25.01 || l.Lng != 121.11 || l.Facts().Ping != 25.5 || l.Facts().Lease != 6 || l.Facts().Rooms != 3 {
		t.Fatal(l)
	}
	r := search.Condition{}
	r.Facilities.Required = []string{"冷氣"}
	r.Facilities.Excluded = []string{"電視"}
	if !r.Matches(l, l.Facts()) {
		t.Fatal("unknown should pass")
	}
	r.Facilities.Required = []string{"電視"}
	if r.Matches(l, l.Facts()) {
		t.Fatal("explicit missing")
	}
	r.Facilities = search.Required{Excluded: []string{"有冰箱"}}
	if r.Matches(l, l.Facts()) {
		t.Fatal("explicit excluded")
	}
}

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func fake(fn func(*http.Request) (int, string)) *http.Client {
	return &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
		code, b := fn(r)
		return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(b)), Header: http.Header{}}, nil
	})}
}

func TestOfflineRun(t *testing.T) {
	a := setup(t)
	raw := strings.Replace(string(a.cfg.Load().Raw), "    filters: [家庭]", "    filters: [家庭]\n    preferences: [空間]", 1)
	c, err := search.Parse([]byte(raw + "\npreferences:\n  空間: {ping: {min: 25}}\n"))
	must(t, err)
	c.Telegram.Chat = -22
	requests := []string{}
	n := nest.Client{DB: a.db, Base: "https://invalid.test", BFF: "https://invalid.test/list"}
	n.HTTP = fake(func(r *http.Request) (int, string) {
		requests = append(requests, r.URL.Path)
		// Skip the persisted delay here. TestManualScrapeProgress verifies timing.
		_, e := a.db.Exec("UPDATE throttle SET next_at=0")
		must(t, e)
		if r.URL.Path == "/list" {
			return 200, `{"data":{"total":"3","items":[{"id":"1","price":"24,000"},{"id":1},{"id":2,"price":10000}],"recomData":[{"id":3}]}}`
		}
		return 200, fixture
	})
	run := func() (store.Counts, error) { return (scanRun{Client: n}).scan(t.Context(), c, "abc", func(string) {}) }
	count, e := run()
	must(t, e)
	if count != (store.Counts{Scraped: 2, Filtered: 1}) || !slices.Equal(requests, []string{"/list", "/1"}) {
		t.Fatal(count, requests)
	}
	check(t, a, "SELECT json_extract(attributes,'$.evaluation.stage') FROM listing_facts WHERE listing_id='1'", "detail")
	check(t, a, "SELECT json_extract(attributes,'$.evaluation.stage') FROM listing_facts WHERE listing_id='2'", "list")
	check(t, a, "SELECT count(*) FROM listings", 2)
	check(t, a, "SELECT filter_names FROM notifications", `["家庭"]`)
	check(t, a, "SELECT json_extract(highlights,'$[0].label') FROM notifications", "坪數 ≥ 25")
	if _, e = run(); e == nil || len(requests) != 2 {
		t.Fatal("cooldown bypassed")
	}
	_, e = a.db.Exec("UPDATE throttle SET round_at=0")
	must(t, e)
	_, e = run()
	must(t, e)
	if len(requests) != 3 {
		t.Fatal("cache miss", requests)
	}
	check(t, a, "SELECT json_extract(attributes,'$.evaluation.stage') FROM listing_facts WHERE listing_id='1'", "cache")
	check(t, a, "SELECT count(*) FROM notifications", 1)
	check(t, a, "SELECT count(*) FROM rent_history", 2)
	check(t, a, "SELECT scraped FROM daily_stats", 4)
	l, e := store.Load(a.db, "1")
	must(t, e)
	if l.Lat != 25.01 || l.Layout != "3房2廳1衛" {
		t.Fatal(l)
	}
}

func TestStop(t *testing.T) {
	a := setup(t)
	n := nest.Client{DB: a.db, BFF: "https://invalid.test/list"}
	calls := 0
	n.HTTP = fake(func(r *http.Request) (int, string) { calls++; return 429, "" })
	_, e := (scanRun{Client: n}).scan(t.Context(), a.cfg.Load(), "run", func(string) {})
	if !errors.Is(e, nest.ErrStopped) || calls != 1 {
		t.Fatal(e, calls)
	}
	check(t, a, "SELECT count(*) FROM daily_stats", 0)
	check(t, a, fmt.Sprintf("SELECT next_at>%d FROM throttle", time.Now().Add(59*time.Minute).UnixMilli()), 1)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if n.Get(ctx, n.BFF, func(io.Reader) error { return nil }) == nil || calls != 1 {
		t.Fatal("did not stop")
	}
}

func TestQueue(t *testing.T) {
	a := setup(t)
	c := a.cfg.Load()
	l := search.Listing{ID: "1", Title: "test"}
	for i, r := range []int{25000, 25000, 0, 23000, 25000} {
		l.Rent = r
		l.Seen = int64(i + 1)
		must(t, store.Save(a.db, l, ""))
	}
	check(t, a, "SELECT count(*) FROM rent_history", 3)
	matches := map[string]search.Matches{"1": {"": {"A", "B"}}}
	commit := func() { must(t, store.Finish(a.db, c, "run", matches)) }
	commit()
	calls := 0
	a.bot = telegram.Bot{URL: "https://invalid.test/", HTTP: fake(func(r *http.Request) (int, string) {
		calls++
		if calls == 1 {
			return 503, "{}"
		}
		var m telegram.Message
		must(t, json.NewDecoder(r.Body).Decode(&m))
		if !strings.Contains(m.Text, "A、B") {
			t.Error(m.Text)
		}
		return 200, `{"ok":true,"result":{"message_id":98}}`
	})}
	deliver := func() error { return a.deliver(t.Context(), "1") }
	if deliver() == nil {
		t.Fatal("expected failure")
	}
	check(t, a, "SELECT status FROM notifications", "failed")
	if !errors.Is(deliver(), sql.ErrNoRows) {
		t.Fatal("early retry")
	}
	_, e := a.db.Exec("UPDATE notifications SET status='sending'")
	must(t, e)
	must(t, store.Initialize(a.db))
	c.Telegram.Chat = -66
	must(t, deliver())
	check(t, a, "SELECT chat_id FROM notifications", -66)
	check(t, a, "SELECT sum(delivered) FROM daily_stats", 1)
	commit()
	if !errors.Is(deliver(), sql.ErrNoRows) || calls != 2 {
		t.Fatal("duplicate")
	}
	_, e = a.db.Exec("INSERT INTO favorites VALUES('1',1)")
	must(t, e)
	must(t, store.Cleanup(a.db, time.Now()))
	check(t, a, "SELECT count(*) FROM listings", 1)
	_, e = a.db.Exec("DELETE FROM favorites")
	must(t, e)
	must(t, store.Cleanup(a.db, time.Now()))
	check(t, a, "SELECT count(*) FROM rent_history", 0)
	check(t, a, "SELECT status FROM notifications", "sent")
}

func TestBaseline(t *testing.T) {
	a := setup(t)
	c := a.cfg.Load()
	c.NotifyOnFirstScan = false
	for i := 1; i <= 2; i++ {
		must(t, store.Finish(a.db, c, "r", map[string]search.Matches{fmt.Sprint(i): {}, "1": {}}))
	}
	check(t, a, "SELECT listing_id FROM baseline_ids", "1")
	check(t, a, "SELECT listing_id FROM notifications", "2")
}

func TestPermissions(t *testing.T) {
	a := setup(t)
	calls := 0
	a.bot = telegram.Bot{URL: "https://invalid.test/", HTTP: fake(func(r *http.Request) (int, string) {
		calls++
		if r.URL.Path != "/answerCallbackQuery" {
			t.Fatal(r.URL)
		}
		return 200, `{"ok":true,"result":true}`
	})}
	var u telegram.Update
	u.Callback.ID = "1"
	u.Callback.From.ID = 123
	u.Callback.Message.Chat.ID = 45
	u.Callback.Data = "bind"
	a.handle(t.Context(), u)
	if calls != 1 || a.cfg.Load().Telegram.Chat != -22 {
		t.Fatal("unexpected bind")
	}
}

func TestBranches(t *testing.T) {
	cfg, e := search.Parse([]byte(`database: test.db
timezone: Asia/Taipei
schedule: "0 * * * *"
search:
  - region: 新北市
    filters: {all_of: [C], any_of: [A,B]}
filters:
  A: {facilities: {required: [冷氣]}}
  B: {facilities: {required: [冰箱]}}
  C: {tags: {required: [近捷運]}}
`))
	must(t, e)
	branches := cfg.Plans["regionid=3"]
	l := search.Listing{}
	ok, names := search.Match(l, branches)
	if !ok || !slices.Equal(names[""], []string{"A", "B", "C"}) {
		t.Fatal(names)
	}
	l.Missing = []string{"冰箱"}
	l.CompleteTags = true
	l.Tags = []string{"近捷運"}
	ok, names = search.Match(l, branches)
	if !ok || !slices.Equal(names[""], []string{"A", "C"}) {
		t.Fatal(names)
	}
	l.Tags = []string{"近捷運站"}
	if ok, _ = search.Match(l, branches); ok {
		t.Fatal("required tag must match exactly")
	}
}

func TestCheckOnly(t *testing.T) {
	raw, e := os.ReadFile("config.example.yaml")
	must(t, e)
	t.Chdir(t.TempDir())
	t.Setenv("TELEGRAM_BOT_TOKEN_FILE", "does-not-exist")
	must(t, os.WriteFile("config.yaml", raw, 0600))
	must(t, execute(t.Context(), []string{"check"}))
	files, e := os.ReadDir(".")
	must(t, e)
	if len(files) != 1 {
		t.Fatal(files)
	}
	must(t, os.WriteFile("config.yaml", []byte("search: corrupt"), 0600))
	if execute(t.Context(), []string{"check"}) == nil {
		t.Fatal("invalid YAML accepted")
	}
}

func TestPhotoFallback(t *testing.T) {
	a := setup(t)
	methods := []string{}
	a.bot = telegram.Bot{URL: "https://invalid.test/", HTTP: fake(func(r *http.Request) (int, string) {
		methods = append(methods, r.URL.Path)
		if r.URL.Path == "/sendPhoto" {
			return 400, `{"ok":false}`
		}
		return 200, `{"ok":true,"result":{"message_id":6}}`
	})}
	id, pending, e := a.bot.PostCard(t.Context(), 1, []string{"https://invalid.test/no.jpg"}, "租屋", nil)
	must(t, e)
	if id != 6 || len(pending) != 1 || !slices.Equal(methods, []string{"/sendPhoto", "/sendMessage"}) {
		t.Fatal(id, methods)
	}
}

func TestFirstScanConfig(t *testing.T) {
	raw := string(setup(t).cfg.Load().Raw)
	raw = strings.Replace(raw, "scrape_on_startup: false\nnotify_on_first_scan: true\n", "", 1)
	for _, tt := range []struct {
		input           string
		startup, notify bool
	}{
		{"", false, true},
		{"initial_scan: notify", false, true},
		{"initial_scan: baseline", false, false},
		{"scrape_on_startup: true\nnotify_on_first_scan: false", true, false},
	} {
		c, err := search.Parse([]byte(raw + "\n" + tt.input))
		must(t, err)
		if c.ScrapeOnStartup != tt.startup || c.NotifyOnFirstScan != tt.notify {
			t.Fatal(tt.input)
		}
	}
	for _, input := range []string{"initial_scan: never", "initial_scan: baseline\nnotify_on_first_scan: true"} {
		if _, err := search.Parse([]byte(raw + "\n" + input)); err == nil {
			t.Fatal(input)
		}
	}
}

func encode(x any) string { b, _ := json.Marshal(x); return string(b) }
