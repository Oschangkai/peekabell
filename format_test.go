package main

import (
	"encoding/json"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/Oschangkai/peekabell/internal/search"
	"github.com/Oschangkai/peekabell/internal/store"
	"github.com/Oschangkai/peekabell/internal/telegram"
)

func TestTelegramCode(t *testing.T) {
	a := setup(t)
	t.Chdir(t.TempDir())
	must(t, os.WriteFile("config.yaml", a.cfg.Load().Raw, 0600))
	loaded, loadErr := search.LoadConfig()
	must(t, loadErr)
	a.cfg.Store(loaded)
	for _, tc := range []struct {
		command, want string
		code          []string
	}{
		{"/id", "使用者：17\n聊天室：-1001234567890", []string{"17", "-1001234567890"}},
		{"/bind", "綁定 🏠 <家> & 17 -1001234567890 為推播的目的地？", []string{"-1001234567890"}},
		{"schedule", "請輸入排程，可輸入 @every 30m 恢復預設，或以 CRON 格式表達，格式可參考網站：https://crontab.cronhub.io/", []string{"@every 30m"}},
		{"0 9 * * *", "已設定排程為：0 9 * * *", []string{"0 9 * * *"}},
	} {
		t.Run(tc.command, func(t *testing.T) {
			var u telegram.Update
			u.Message.From.ID = 17
			u.Message.Chat.ID = -1001234567890
			u.Message.Chat.Title = "🏠 <家> & 17"
			u.Message.Text = tc.command
			if tc.command == "schedule" {
				u.Callback.ID = "cb"
				u.Callback.From = u.Message.From
				u.Callback.Data = "schedule"
				u.Callback.Message = u.Message
				u.Callback.Message.ID = 99
			}
			if tc.command == "/id" {
				a.admins = nil
				defer func() { a.admins = map[int64]bool{17: true} }()
			}
			var replies int
			a.bot = telegram.Bot{URL: "https://invalid.test/", HTTP: fake(func(r *http.Request) (int, string) {
				if r.URL.Path == "/answerCallbackQuery" {
					return 200, `{"ok":true,"result":true}`
				}
				replies++
				var p struct {
					Text     string
					Entities []struct {
						Type           string
						Offset, Length int
					}
				}
				must(t, json.NewDecoder(r.Body).Decode(&p))
				if p.Text != tc.want {
					t.Errorf("got %q want %q", p.Text, tc.want)
				}
				units := utf16.Encode([]rune(p.Text))
				var codes []string
				for _, e := range p.Entities {
					if e.Type != "code" || e.Offset < 0 || e.Length <= 0 || e.Offset+e.Length > len(units) {
						t.Fatal("invalid entity", e)
					}
					codes = append(codes, string(utf16.Decode(units[e.Offset:e.Offset+e.Length])))
				}
				if !slices.Equal(codes, tc.code) {
					t.Errorf("copyable spans %v, want %v", codes, tc.code)
				}
				return 200, `{"ok":true,"result":{"message_id":99}}`
			})}
			a.handle(t.Context(), u)
			if replies != 1 {
				t.Fatal(replies)
			}
		})
	}
}

func TestListingFormat(t *testing.T) {
	a := setup(t)
	l := search.Listing{ID: "5", Rent: 27000, URL: "https://invalid.test/5", Summary: search.Summary{Region: "台北市", Section: "文山區", Kind: "整層住家", Layout: "3房2廳1衛", Area: "25坪", Floor: "3F/5F", Address: "興隆路", Community: "寶來", Tags: []string{"優選好屋", "近捷運"}}, Detail: search.Detail{Info: map[string]string{"電梯": "無", "水費": "臺水繳費", "最短租期": "一年", "屋齡": "42年"}, Provided: []string{"冷氣"}, Missing: []string{"網路"}}}
	_, e := a.db.Exec(`INSERT INTO notifications(listing_id,status,filter_names) VALUES('5','sent','["家庭"]')`)
	must(t, e)
	for mode, want := range map[string]string{
		"compact": "找到符合篩選 家庭 的結果\n\n[台北市文山區] 3房2廳1衛 · 25坪 · 3F/5F\n$27,000 · 興隆路\n\nhttps://invalid.test/5",
		"default": "找到符合篩選 家庭 的結果\nhttps://invalid.test/5\n\n📍 台北市 文山區\n💰 27,000元/月\n🏢 整層住家 · 3房2廳1衛 · 25坪 · 3F/5F\n🗺 興隆路\n🛗 電梯：無\n💵 房屋價格\n  • 水費：臺水繳費\n📋 租住說明\n  • 最短租期：一年\n🛋 提供設備：冷氣\n🚫 未提供設備：網路",
		"full":    "找到符合篩選 家庭 的結果\n\n💰 27,000元/月\n📍 台北市 文山區\n🗺 興隆路\n🏘 社區：寶來\n⭐ 優選物件\n🏢 整層住家 · 3房2廳1衛 · 25坪 · 3F/5F\n🛗 電梯：無\n🏷 優選好屋、近捷運\n📐 基礎資料\n  • 屋齡：42年\n💵 房屋價格\n  • 水費：臺水繳費\n📋 租住說明\n  • 最短租期：一年\n🛋 提供設備：冷氣\n🚫 未提供設備：網路\n\nhttps://invalid.test/5",
	} {
		got, k := a.card(l, mode)
		if got != want || !strings.Contains(encode(k), "查看價格紀錄") {
			t.Errorf("%s: %s", mode, got)
		}
	}
}

func TestPriceHistoryFormat(t *testing.T) {
	a := setup(t)
	for i, rent := range []int{25000, 23000, 24000} {
		must(t, store.Save(a.db, search.Listing{ID: "5", Seen: time.Date(2026, 12, 15+3*i, 1, 0, 0, 0, time.UTC).UnixMilli(), Rent: rent}, ""))
	}
	text, _ := a.history("5", a.cfg.Load().Zone, 0)
	if text != "租金紀錄（元／月）\n12/21 09:00  24,000（+1,000）\n12/18 09:00  23,000（−2,000）\n12/15 09:00  25,000（首次記錄）" {
		t.Fatal(text)
	}
}

func TestFavoriteNavigation(t *testing.T) {
	a := setup(t)
	var keys telegram.Keyboard
	var methods []string
	attached := false
	a.bot = telegram.Bot{URL: "https://invalid.test/", HTTP: fake(func(r *http.Request) (int, string) {
		if r.URL.Path == "/answerCallbackQuery" {
			return 200, `{"ok":true,"result":true}`
		}
		if r.URL.Path == "/sendPhoto" || r.URL.Path == "/sendMediaGroup" {
			t.Fatal("unexpected resend")
		}
		if r.URL.Path == "/deleteMessage" {
			attached = false
			return 200, `{"ok":true,"result":true}`
		}
		var p struct {
			Media  struct{ Type, Media, Caption string }
			ID     int64 `json:"message_id"`
			Markup struct {
				Keys telegram.Keyboard `json:"inline_keyboard"`
			} `json:"reply_markup"`
		}
		must(t, json.NewDecoder(r.Body).Decode(&p))
		keys = p.Markup.Keys
		if r.URL.Path == "/editMessageMedia" {
			if p.ID != 99 || p.Media.Type != "photo" || !strings.HasPrefix(p.Media.Media, "https://invalid.test/") || p.Media.Caption == "" || len(keys) == 0 {
				t.Fatal(p)
			}
			methods = append(methods, strings.TrimPrefix(p.Media.Media, "https://invalid.test/"))
			attached = true
		}
		return 200, `{"ok":true,"result":{"message_id":99}}`
	})}
	for i := 1; i <= 11; i++ {
		id := strconv.Itoa(i)
		l := search.Listing{ID: id, Title: "物件" + id, Seen: 1, Rent: 23000}
		if i <= 2 {
			l.Photos = []string{"https://invalid.test/a", "https://invalid.test/b"}[:i]
		}
		must(t, store.Save(a.db, l, ""))
		_, e := a.db.Exec("INSERT INTO favorites VALUES(?,?)", id, i)
		must(t, e)
	}
	click := func(data string) {
		var u telegram.Update
		u.Callback.ID = "cb"
		u.Callback.From.ID = 17
		u.Callback.Data = data
		u.Callback.Message.ID = 99
		if attached {
			u.Callback.Message.Photo = []any{1}
		}
		u.Callback.Message.Chat.ID = -22
		a.handle(t.Context(), u)
	}
	find := func(text string) string {
		for _, row := range keys {
			for _, b := range row {
				if b["text"] == text {
					return b["callback_data"].(string)
				}
			}
		}
		return ""
	}
	click("view:1:full")
	if find("回上一頁") != "" || find("🖼 查看圖片（1）") != "" {
		t.Fatal("ordinary notifications must not link to favorites")
	}
	text, buttons := a.favorites(0)
	if len(buttons[0]) != 5 || strings.Count(text, "\n") != 5 || !strings.Contains(text, "1｜$23,000 · 物件11") {
		t.Fatal(text, buttons)
	}
	click("favorites:0")
	click(find("下一頁"))
	click(find("4"))
	if strings.Contains(encode(keys), "查看圖片") {
		t.Fatal(keys)
	}
	click(find("回上一頁"))
	click(find("5"))
	if strings.Join(methods, ",") != "a" {
		t.Fatal(methods)
	}
	click(find("🖼 查看圖片（2）"))
	click(find("下一張"))
	click(find("返回物件"))
	click(find("回上一頁"))
	click(find("下一頁"))
	for _, key := range []string{"1", "完整", "查看價格紀錄", "返回物件"} {
		data := find(key)
		if data == "" {
			t.Fatal("missing button", key)
		}
		click(data)
	}
	if find("🖼 查看圖片（1）") != "" {
		t.Fatal(keys)
	}
	if strings.Join(methods, ",") != "a,b,a,a" {
		t.Fatal(methods)
	}
	if find("回上一頁") != "favorites:10" {
		t.Fatal("wrong favorites page", keys)
	}
}

func TestRulesQuote(t *testing.T) {
	a := setup(t)
	base := strings.ReplaceAll(string(a.cfg.Load().Raw), "家庭", "🏠家")
	before, rest, _ := strings.Cut(base, "search:\n")
	item, after, _ := strings.Cut(rest, "\nfilters:")
	for _, size := range []int{1, 30} {
		raw := before + "search:\n" + strings.Repeat(item+"\n", size) + "filters:" + after
		cfg, err := search.Parse([]byte(raw))
		must(t, err)
		a.cfg.Store(cfg)
		var u telegram.Update
		u.Callback.ID = "cb"
		u.Callback.Message.ID = 23
		u.Callback.Message.Chat.ID = -22
		u.Callback.From.ID = 17
		next := "rules"
		var pages []string
		a.bot = telegram.Bot{URL: "https://invalid.test/", HTTP: fake(func(r *http.Request) (int, string) {
			if r.URL.Path == "/answerCallbackQuery" {
				return 200, `{"ok":true,"result":true}`
			}
			var p struct {
				Text     string
				Entities []struct {
					Type           string
					Offset, Length int
				}
				Markup struct {
					Keys telegram.Keyboard `json:"inline_keyboard"`
				} `json:"reply_markup"`
			}
			must(t, json.NewDecoder(r.Body).Decode(&p))
			if r.URL.Path != "/editMessageText" || len(p.Entities) != 1 || p.Entities[0].Type != "expandable_blockquote" || p.Entities[0].Offset != 0 || p.Entities[0].Length != len(utf16.Encode([]rune(p.Text))) {
				t.Fatal("expected a native quote covering all text")
			}
			if !strings.Contains(encode(p.Markup.Keys), `"callback_data":"menu"`) {
				t.Fatal("missing return button")
			}
			for _, row := range p.Markup.Keys {
				for _, b := range row {
					if b["text"] == "下一頁" {
						next = b["callback_data"].(string)
					}
				}
			}
			pages = append(pages, p.Text)
			return 200, `{"ok":true,"result":{"message_id":23}}`
		})}
		for next != "" && len(pages) < 10 {
			u.Callback.Data = next
			next = ""
			a.handle(t.Context(), u)
		}
		text := strings.Join(pages, "")
		if !strings.Contains(text, "板橋區") || !strings.Contains(text, "冰箱") || strings.Count(text, "🏠") != size+1 || (size > 1 && len(pages) < 2) || strings.Contains(text, "database") || strings.Contains(text, "telegram:") {
			t.Fatalf("incorrect rule content: pages=%d size=%d emojis=%d %.500s", len(pages), size, strings.Count(text, "🏠"), text)
		}
	}
}

func TestNamedSearch(t *testing.T) {
	a := setup(t)
	raw := `database: test.db
timezone: Asia/Taipei
search:
  - name: 合租
    region: 新北市
    filters: [好多室友, 室友一起, 禁菸]
  - name: 通勤
    region: 新北市
    filters: [捷運]
filters:
  好多室友: {}
  室友一起: {}
  禁菸: {excluded_keywords: [可吸菸]}
  捷運: {}
`
	c, err := search.Parse([]byte(raw))
	must(t, err)
	if len(c.Plans) != 1 {
		t.Fatal("name changed query planning", c.Plans)
	}
	l := search.Listing{ID: "7", Title: "可吸菸", Seen: 1, Rent: 20000, URL: "https://invalid.test/7"}
	ok, groups := search.Match(l, c.Plans["regionid=3"])
	if !ok {
		t.Fatal("expected match")
	}
	must(t, store.Save(a.db, l, ""))
	must(t, store.Finish(a.db, c, "first", map[string]search.Matches{l.ID: groups}))
	must(t, store.Finish(a.db, c, "later", map[string]search.Matches{l.ID: {"改名": {}}}))
	check(t, a, "SELECT count(*) FROM notifications", 1)
	for _, mode := range search.Formats {
		text, _ := a.card(l, mode)
		if !strings.HasPrefix(text, "找到 合租 符合篩選 好多室友、室友一起 的結果\n找到 通勤 符合篩選 捷運 的結果\n") {
			t.Fatal(text)
		}
	}
	if telegram.MatchHeading(search.Matches{"合租": {}}) != "找到 合租 符合條件的結果" {
		t.Fatal("missing unfiltered name")
	}
	if _, err := search.Parse([]byte(strings.Replace(raw, "合租", "'   '", 1))); err == nil {
		t.Fatal("accepted blank name")
	}
}

func TestFavoritePhotoOrigin(t *testing.T) {
	a := setup(t)
	const chat int64 = -1001234567890
	l := search.Listing{ID: "32", Title: "test", Seen: 1, Photos: []string{"a", "b"}}
	must(t, store.Save(a.db, l, ""))
	_, err := a.db.Exec("INSERT INTO notifications(listing_id,status,chat_id,message_id) VALUES('32','sent',?,99)", chat)
	must(t, err)
	for _, tc := range []struct {
		chat int64
		want string
	}{{chat, "https://t.me/c/1234567890/99"}, {chat - 1, ""}, {17, ""}, {-22, ""}} {
		row := a.favoritePhotos(tc.chat, l)
		url, _ := row[0]["url"].(string)
		if url != tc.want || row[len(row)-1]["callback_data"] != "photos:32" {
			t.Fatal(row)
		}
	}
	_, err = a.db.Exec("INSERT INTO album_links VALUES('32',101)")
	must(t, err)
	if row := a.favoritePhotos(chat, l); row[0]["url"] != "https://t.me/c/1234567890/101" {
		t.Fatal(row)
	}
}

func TestPublicID(t *testing.T) {
	a := setup(t)
	var replies int
	a.bot = telegram.Bot{URL: "https://invalid.test/", HTTP: fake(func(r *http.Request) (int, string) {
		var p struct{ Text string }
		must(t, json.NewDecoder(r.Body).Decode(&p))
		if p.Text != "使用者：42\n聊天室：-22" {
			t.Fatal(p)
		}
		replies++
		return 200, `{"ok":true,"result":{"message_id":1}}`
	})}
	var u telegram.Update
	u.Message.From.ID = 42
	u.Message.Chat.ID = -22
	for _, cmd := range []string{"/id", "/id@ExampleBot", "/config", "/favorite", "/info"} {
		u.Message.Text = cmd
		a.handle(t.Context(), u)
	}
	if replies != 2 {
		t.Fatal(replies)
	}
}
