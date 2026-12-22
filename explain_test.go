package main

import (
	"database/sql"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Oschangkai/peekabell/internal/search"
	"github.com/Oschangkai/peekabell/internal/store"
)

func TestExplain(t *testing.T) {
	a := setup(t)
	l := search.Listing{ID: "42", Seen: 1, Rent: 25000, Title: "近捷運"}
	l.Missing = []string{"冰箱"}
	limit := 23000
	rules := []search.Branch{
		{Search: "合租", Names: []string{"家庭", "低預算"}, Rules: []search.Condition{{Price: search.Bounds{Max: &limit}}, {Facilities: search.Required{Required: []string{"有冰箱", "冷氣"}}}, {Excluded: []string{"捷運"}}}},
		{Search: "合租", Names: []string{"寬鬆"}, Rules: []search.Condition{{Facilities: search.Required{Required: []string{"冷氣"}}}}},
	}
	groups, ev := search.Evaluate(l, rules, "detail")
	if len(groups["合租"]) != 1 || groups["合租"][0] != "寬鬆" {
		t.Fatal(groups)
	}
	l.Evaluation = ev
	must(t, store.Save(a.db, l, ""))
	_, err := a.db.Exec("INSERT INTO notifications(listing_id,status,sent_at) VALUES('42','sent',1000)")
	must(t, err)
	read := func(id string, wants ...string) string {
		t.Helper()
		body, err := explain(a.db, time.UTC, id)
		must(t, err)
		for _, want := range wants {
			if !strings.Contains(body, want) {
				t.Fatalf("missing %s in %s", want, body)
			}
		}
		return body
	}
	read("42", "家庭＋低預算｜排除", "月租 ≤ 23000（實際：25000）", "必備設備 冰箱", "排除關鍵字「捷運」", "寬鬆｜符合", "無法確認（不據此排除） 必備設備 冷氣", "已發送 1970-01-01 00:00:01")
	l.Seen++
	_, l.Evaluation = search.Evaluate(l, rules[1:], "cache")
	must(t, store.Save(a.db, l, ""))
	if strings.Contains(read("42", "快取詳情", "已發送"), "低預算") {
		t.Fatal("stale reasons")
	}
	must(t, store.Save(a.db, search.Listing{ID: "88", Seen: 1}, ""))
	_, err = a.db.Exec("INSERT INTO baseline_ids VALUES('88')")
	must(t, err)
	read("88", "尚無篩選紀錄", "首次掃描基準")
	read("99", "查無物件")
	text := strings.Repeat("🌻\n", 2500) + strings.Repeat("長", 8000)
	parts := explainParts(text)
	if strings.Join(parts, "") != text {
		t.Fatal("split lost content")
	}
	for _, p := range parts {
		if len([]rune(p)) > 3800 {
			t.Fatal("too long")
		}
	}
}

func TestExplainCLI(t *testing.T) {
	b, err := os.ReadFile("config.example.yaml")
	must(t, err)
	t.Chdir(t.TempDir())
	t.Setenv("TELEGRAM_BOT_TOKEN_FILE", "missing-token")
	must(t, os.WriteFile("config.yaml", b, 0600))
	for _, args := range [][]string{{"explain"}, {"explain", "-1"}, {"explain", "42", "1"}, {"explain", "42"}} {
		if execute(t.Context(), args) == nil {
			t.Fatal(args)
		}
	}
	if _, err = os.Stat("peekabell.db"); !os.IsNotExist(err) {
		t.Fatal("created database")
	}
	db, err := sql.Open("sqlite", "peekabell.db")
	must(t, err)
	defer db.Close()
	must(t, store.Initialize(db))
	must(t, os.WriteFile("peekabell.db.lock", nil, 0600))
	must(t, execute(t.Context(), []string{"explain", "42"}))
}
