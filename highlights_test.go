package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Oschangkai/peekabell/internal/search"
	"github.com/Oschangkai/peekabell/internal/store"
	"github.com/Oschangkai/peekabell/internal/telegram"
)

func TestHighlights(t *testing.T) {
	a := setup(t)
	c, err := search.Parse([]byte(`database: test.db
timezone: Asia/Taipei
search:
  - name: 新店
    region: 新北市
    preferences: [生活便利]
preferences:
  生活便利:
    facilities: [天然瓦斯, 洗衣機, 冰箱]
    features: [有陽台]
`))
	must(t, err)
	a.cfg.Store(c)
	l := search.Listing{ID: "42", Title: "近捷運", Seen: 1000, Detail: search.Detail{Provided: []string{"天然瓦斯"}, Missing: []string{"洗衣機"}}}
	save := func() {
		groups, ev := search.Evaluate(l, c.Plans[c.QueryOrder()[0]], "detail")
		l.Evaluation = ev
		must(t, store.Save(a.db, l, ""))
		must(t, store.Finish(a.db, c, "first", map[string]search.Matches{l.ID: groups}))
	}
	save()
	body, err := explain(a.db, time.UTC, "42")
	must(t, err)
	for _, want := range []string{"✅ 生活便利｜天然瓦斯", "➖ 生活便利｜洗衣機", "❔ 生活便利｜冰箱"} {
		if !strings.Contains(body, want) {
			t.Fatal(body)
		}
	}
	must(t, store.SetFavorite(a.db, "42", true))
	l.Seen++
	l.Provided = []string{"冰箱"}
	l.Tags = []string{"有陽台"}
	save()
	must(t, store.Initialize(a.db))
	for _, format := range search.Formats {
		text, k := a.card(l, format)
		if !strings.Contains(text, "✨ 天然瓦斯") || !strings.Contains(encode(k), "✨ 亮點 1") {
			t.Fatal(text, k)
		}
	}
	text, _ := a.favorites(0)
	if !strings.Contains(text, "✨2") {
		t.Fatal(text)
	}
	var keys telegram.Keyboard
	var reply string
	a.bot = telegram.Bot{URL: "https://invalid.test/", HTTP: fake(func(r *http.Request) (int, string) {
		if r.URL.Path == "/answerCallbackQuery" {
			return 200, `{"ok":true,"result":true}`
		}
		var p struct {
			Caption string
			ID      int64 `json:"message_id"`
			Markup  struct {
				Keys telegram.Keyboard `json:"inline_keyboard"`
			} `json:"reply_markup"`
		}
		must(t, json.NewDecoder(r.Body).Decode(&p))
		if r.URL.Path != "/editMessageCaption" || p.ID != 19 {
			t.Fatal(r.URL.Path, p)
		}
		reply, keys = p.Caption, p.Markup.Keys
		return 200, `{"ok":true,"result":{"message_id":19}}`
	})}
	click := func(data string) {
		var u telegram.Update
		u.Callback.ID = "cb"
		u.Callback.From.ID = 17
		u.Callback.Message.Chat.ID = -22
		u.Callback.Message.ID = 19
		u.Callback.Message.Photo = []any{1}
		u.Callback.Data = data
		a.handle(t.Context(), u)
	}
	click("hl:42:full:0")
	if !strings.Contains(reply, "✓ 天然瓦斯") || !strings.Contains(encode(keys), "view:42:full") {
		t.Fatal(reply, keys)
	}
	click("fav:5:hl:42:compact:0")
	if !strings.Contains(reply, "✓ 冰箱") || !strings.Contains(reply, "✓ 有陽台") || !strings.Contains(encode(keys), "fav:5:view:42:compact") {
		t.Fatal(reply, keys)
	}
	click("fav:5:view:42:compact")
	if !strings.Contains(reply, "✨ 冰箱、有陽台") || !strings.Contains(encode(keys), "favorites:5") {
		t.Fatal(reply, keys)
	}
}

func TestHighlightPages(t *testing.T) {
	var items []search.Highlight
	for i := 0; i < 8; i++ {
		group := "生活"
		if i%2 == 1 {
			group = "空間"
		}
		items = append(items, search.Highlight{Group: group, Label: strings.Repeat("有", 2+i)})
	}
	first, k := telegram.HighlightPage("42", "compact", items, 0)
	if strings.Count(first, "✓") != 6 || strings.Count(first, "生活") != 1 || strings.Count(first, "空間") != 1 || k[0][0]["callback_data"] != "hl:42:compact:1" {
		t.Fatal(first, k)
	}
	second, k := telegram.HighlightPage("42", "compact", items, 1)
	if strings.Count(second, "✓") != 2 || k[0][0]["callback_data"] != "hl:42:compact:0" {
		t.Fatal(second, k)
	}
	for mode, want := range map[string]string{"compact": " +5", "default": " +2", "full": "有、有"} {
		text := telegram.ListingText(search.Listing{}, mode, nil, items)
		if !strings.Contains(text, want) {
			t.Fatal(mode, text)
		}
	}
}
