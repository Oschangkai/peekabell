package main

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/Oschangkai/peekabell/internal/search"
	"github.com/Oschangkai/peekabell/internal/store"
	"github.com/Oschangkai/peekabell/internal/telegram"
)

type botCommand struct {
	Command     string `json:"command"`
	Description string `json:"description"`
}

func (a *app) commands() []botCommand {
	commands := []botCommand{{"id", "查詢使用者與聊天室 ID"}}
	if len(a.admins) == 0 {
		return commands
	}
	return append(commands,
		botCommand{"start", "查看可用指令"},
		botCommand{"bind", "綁定通知聊天室"},
		botCommand{"scrape", "立即搜尋租屋物件"},
		botCommand{"explain", "查詢物件篩選原因"},
		botCommand{"info", "查看排程與統計"},
		botCommand{"config", "查看條件、調整排程與格式"},
		botCommand{"favorite", "查看最愛物件"},
		botCommand{"verbose", "切換排程詳細回報"},
		botCommand{"ping", "確認機器人狀態"})
}

// The previous bot set a group override. Updating the default alone leaves
// the legacy menu visible in groups.
func (a *app) registerCommands(ctx context.Context) {
	cmds := a.commands()
	for _, scope := range []string{"default", "all_group_chats"} {
		p := telegram.Fields{"scope": telegram.Fields{"type": scope}, "commands": cmds}
		if err := a.bot.Call(ctx, "setMyCommands", p, nil); err != nil {
			telegramLog.warn("registration_failed", "Telegram 指令註冊失敗", "scope", scope, "error", err)
		} else {
			telegramLog.info("registered", "Telegram 指令已註冊", "scope", scope, "count", len(cmds))
		}
	}
}

func (a *app) help() string {
	var lines []string
	for _, c := range a.commands() {
		lines = append(lines, "/"+c.Command+"  "+c.Description)
	}
	return strings.Join(lines, "\n")
}

var labels = map[string]string{"compact": "精簡", "default": "預設", "full": "完整"}

func formatButtons(prefix string) []telegram.Fields {
	var row []telegram.Fields
	for _, s := range search.Formats {
		row = append(row, telegram.Button(labels[s], prefix+s))
	}
	return row
}

func (a *app) card(l search.Listing, format string) (string, telegram.Keyboard) {
	return a.listingCard(l, format, false)
}

func (a *app) listingCard(l search.Listing, format string, latest bool) (string, telegram.Keyboard) {
	fav, names, highlights, err := store.ListingState(a.db, l.ID, latest)
	if err != nil {
		dbLog.warn("listing_state_failed", "讀取物件狀態失敗", "error", err)
	}
	star := telegram.Button("加為最愛", "add:"+l.ID)
	if fav {
		star = telegram.Button("移除最愛", "remove:"+l.ID)
	}
	k := telegram.Keyboard{formatButtons("view:" + l.ID + ":"), {star, telegram.Button("查看價格紀錄", "price:"+l.ID)}}
	if len(highlights) > 0 {
		k = append(k, []telegram.Fields{telegram.Button(fmt.Sprintf("✨ 亮點 %d", len(highlights)), "hl:"+l.ID+":"+format+":0")})
	}
	return telegram.ListingText(l, format, names, highlights), k
}

func (a *app) info(c *search.Config) string {
	s, err := a.getStats(c.Zone)
	if err != nil {
		dbLog.warn("stats_failed", "統計讀取失敗", "error", err)
		return "統計讀取失敗，請稍後再試。"
	}
	status := "目前待命"
	if s.progress != "" {
		kind := "排程"
		if s.manual {
			kind = "手動"
		}
		status = kind + "爬取中\n" + s.progress
	}
	return fmt.Sprintf("運作 %s · %s %s · %s\n%s\n\n本次排程 %s\n今日累計 %s\n啟動後累計 %s\n歷史總計 %s", time.Since(a.start).Round(time.Second), c.Schedule, c.Timezone, labels[c.Telegram.Format], status, s.last, s.day, s.total, s.all)
}

func (a *app) history(id string, zone *time.Location, offset int) (string, telegram.Keyboard) {
	entries, err := store.GetRentHistory(a.db, id, offset, 21)
	if err != nil {
		return "讀取失敗", nil
	}

	lines := []string{}
	k := telegram.Keyboard{}
	for _, entry := range entries {
		if len(lines) == 20 {
			k = append(k, []telegram.Fields{telegram.Button("較早", fmt.Sprintf("price:%s:%d", id, offset+20))})
			break
		}
		diff := entry.Diff
		s := "首次記錄"
		if diff != nil {
			if *diff < 0 {
				s = "−" + telegram.Money(-*diff)
			} else {
				s = "+" + telegram.Money(*diff)
			}
		}
		lines = append(lines, fmt.Sprintf("%s  %s（%s）", entry.At.In(zone).Format("01/02 15:04"), telegram.Money(entry.Rent), s))
	}
	if offset > 0 {
		k = append(k, []telegram.Fields{telegram.Button("較新", fmt.Sprintf("price:%s:%d", id, offset-20))})
	}
	if len(lines) == 0 {
		lines = append(lines, "尚無價格紀錄")
	}
	return "租金紀錄（元／月）\n" + strings.Join(lines, "\n"), append(k, []telegram.Fields{telegram.Button("返回物件", "view:"+id)})
}

func (a *app) favorites(offset int) (string, telegram.Keyboard) {
	const size = 5
	offset = max(0, offset)
	entries, err := store.GetFavorites(a.db, offset, size+1)
	if err != nil {
		return "讀取失敗", nil
	}
	if len(entries) == 0 {
		if offset > 0 {
			return a.favorites(0)
		}
		return "尚無最愛物件", nil
	}
	var body strings.Builder
	fmt.Fprintf(&body, "⭐ 最愛物件 · 第 %d 頁", offset/size+1)
	var choices, nav []telegram.Fields
	for i, entry := range entries[:min(len(entries), size)] {
		label := strconv.Itoa(i + 1)
		title := strings.Join(strings.Fields(entry.Title), " ")
		rent := "租金未詳"
		if entry.Rent > 0 {
			rent = "$" + telegram.Money(entry.Rent)
		}
		fmt.Fprintf(&body, "\n%s｜%s · %s", label, rent, telegram.Clip(search.First(title, entry.ID), 13))
		if entry.Highlights > 0 {
			fmt.Fprintf(&body, " ✨%d", entry.Highlights)
		}
		choices = append(choices, telegram.Button(label, fmt.Sprintf("fav:%d:view:%s", offset, entry.ID)))
	}
	k := telegram.Keyboard{choices}
	if offset > 0 {
		nav = append(nav, telegram.Button("上一頁", fmt.Sprintf("favorites:%d", max(0, offset-size))))
	}
	if len(entries) > size {
		nav = append(nav, telegram.Button("下一頁", fmt.Sprintf("favorites:%d", offset+size)))
	}
	if len(nav) > 0 {
		k = append(k, nav)
	}
	return body.String(), k
}

func (a *app) favoritePhotos(chat int64, l search.Listing) []telegram.Fields {
	var row []telegram.Fields
	// Telegram private message links use the channel ID without the Bot API offset.
	const channelOffset int64 = 1_000_000_000_000
	if chat < -channelOffset && chat > -2*channelOffset {
		mid, err := store.PhotoOrigin(a.db, l.ID, chat)
		if err != nil {
			dbLog.warn("photo_origin_failed", "無法讀取原訊息", "error", err)
		}
		if mid > 0 {
			row = append(row, telegram.Fields{"text": "↗ 查看原圖訊息", "url": fmt.Sprintf("https://t.me/c/%d/%d", -chat-channelOffset, mid)})
		}
	}
	if len(l.Photos) > 1 {
		label := fmt.Sprintf("🖼 查看圖片（%d）", len(l.Photos))
		if len(row) > 0 {
			label = "原地翻閱"
		}
		row = append(row, telegram.Button(label, "photos:"+l.ID))
	}
	return row
}

func (a *app) handle(ctx context.Context, u telegram.Update) {
	m := u.Message
	from := m.From
	cb := u.Callback
	var id int64
	photo := ""
	cmd, _, _ := strings.Cut(strings.TrimSpace(m.Text), "@")
	args := strings.Fields(m.Text)
	if len(args) > 0 && strings.SplitN(args[0], "@", 2)[0] == "/explain" {
		cmd = "/explain"
	}
	if cb.ID != "" {
		m = cb.Message
		from = cb.From
		id = m.ID
		cmd = cb.Data
		if len(m.Photo) > 0 {
			photo = "attached"
		}
		p := telegram.Fields{"callback_query_id": cb.ID}
		if !a.admins[from.ID] {
			p["text"] = "🔐 沒有權限"
			p["show_alert"] = true
		}
		a.bot.Call(ctx, "answerCallbackQuery", p, nil)
	}
	chat := m.Chat.ID
	if chat == 0 || from.ID == 0 {
		return
	}
	// Carry the favorites page through format changes and rent history.
	var favoritePage string
	if cb.ID != "" && strings.HasPrefix(cmd, "fav:") {
		favoritePage, cmd, _ = strings.Cut(strings.TrimPrefix(cmd, "fav:"), ":")
		if !search.IsDigits(favoritePage) {
			return
		}
	}
	var cover string
	show := func(s string, k telegram.Keyboard, entities ...telegram.Fields) {
		if favoritePage != "" {
			for _, row := range k {
				for _, b := range row {
					if data, ok := b["callback_data"].(string); ok {
						b["callback_data"] = "fav:" + favoritePage + ":" + data
					}
				}
			}
			if !strings.HasPrefix(cmd, "price:") {
				k = append(k, []telegram.Fields{telegram.Button("回上一頁", "favorites:"+favoritePage)})
			}
		}
		if cover != "" {
			err := a.bot.EditCover(ctx, chat, id, cover, s, k)
			if err == nil {
				return
			}
			telegramLog.warn("favorite_cover_failed", "無法顯示最愛封面", "error", err)
			if api, ok := err.(telegram.APIError); !ok || api.Code != 400 {
				return
			}
		}
		if id != 0 && k == nil {
			k = telegram.Keyboard{}
		}
		if _, e := a.bot.Message(ctx, chat, id, photo, s, k, entities...); e != nil {
			telegramLog.warn("reply_failed", "無法回覆", "error", e)
		}
	}
	showCode := func(k telegram.Keyboard, parts ...string) {
		text, entities := telegram.InlineCode(parts...)
		show(text, k, entities...)
	}
	if cb.ID == "" {
		for _, entry := range a.commands() {
			if cmd == "/"+entry.Command {
				telegramLog.info("command", "收到 Telegram 指令", "command", cmd, "admin", a.admins[from.ID])
				break
			}
		}
	}
	if cmd == "/id" {
		showCode(nil, "使用者：", fmt.Sprint(from.ID), "\n聊天室：", fmt.Sprint(chat))
		return
	}
	if !a.admins[from.ID] {
		return
	}
	c := a.cfg.Load()
	change := func(key string, v any) bool {
		next, e := c.Change(key, v)
		if e != nil {
			show("無法儲存，請檢查設定與寫入權限", nil)
			return false
		}
		a.cfg.Store(next)
		configLog.info("saved", "設定已儲存", "field", key)
		c = next
		return true
	}
	if cb.ID == "" && a.waiting[from.ID] == chat && !strings.HasPrefix(cmd, "/") {
		if _, e := search.ParseSchedule(m.Text); m.Text != search.DefaultSchedule && e != nil {
			show("輸入錯誤，請重新輸入排程", nil)
			return
		}
		if change("schedule", m.Text) {
			delete(a.waiting, from.ID)
			showCode(nil, "已設定排程為：", m.Text)
		}
		return
	}
	action, arg, _ := strings.Cut(cmd, ":")
	if cb.ID == "" && !strings.HasPrefix(action, "/") {
		return
	}
	title := search.First(m.Chat.Title, from.First, fmt.Sprint(chat))
	switch action {
	case "/start", "/help":
		show(a.help(), nil)
	case "/crawl":
		show("請改用 /scrape 立即搜尋。", nil)
	case "/ai", "/pending", "/update_regions":
		show("此指令已停用。請用 /start 查看可用指令。", nil)
	case "/ping":
		show("pong", nil)
	case "/bind":
		showCode(telegram.Keyboard{{telegram.Button("✅", "bind"), telegram.Button("❌", fmt.Sprintf("cancel:%d", m.ID))}}, "綁定 "+title+" ", fmt.Sprint(chat), " 為推播的目的地？")
	case "bind":
		show("💾 儲存中...", nil)
		if change("telegram.chat_id", chat) {
			show("✅ 綁定「"+title+"」成功", nil)
		}
	case "cancel":
		show("已取消綁定", nil)
		orig, _ := strconv.ParseInt(arg, 10, 64)
		time.AfterFunc(30*time.Second, func() {
			for _, mid := range []int64{id, orig} {
				a.bot.Call(ctx, "deleteMessage", telegram.Fields{"chat_id": chat, "message_id": mid}, nil)
			}
		})
	case "/explain":
		if cb.ID != "" || len(args) != 2 || !validListingID(args[1]) {
			show("用法：/explain 18953821", nil)
			return
		}
		body, err := explain(a.db, c.Zone, args[1])
		if err != nil {
			telegramLog.warn("explain_failed", "查詢篩選紀錄失敗", "error", err)
			show("無法讀取篩選紀錄", nil)
			return
		}
		for _, part := range explainParts(body) {
			showCode(nil, "物件 ID ", args[1], "\n"+part)
		}
	case "/info":
		show(a.info(c), nil)
	case "/config", "/menu", "menu":
		delete(a.waiting, from.ID)
		show("請選擇要設定的項目", telegram.Keyboard{{telegram.Button("排程", "schedule"), telegram.Button("查看條件", "rules"), telegram.Button("回應格式", "format")}})
	case "schedule":
		if a.waiting == nil {
			a.waiting = make(map[int64]int64)
		}
		a.waiting[from.ID] = chat
		showCode(telegram.Keyboard{{telegram.Button("返回", "menu")}}, "請輸入排程，可輸入 ", search.DefaultSchedule, " 恢復預設，或以 CRON 格式表達，格式可參考網站：https://crontab.cronhub.io/")
	case "rules":
		page, _ := strconv.Atoi(arg)
		text, k, quote := telegram.QuotedRules(c.RulesText, page)
		show(text, k, quote)
	case "format":
		show("請選擇要設定的回應格式", telegram.Keyboard{{telegram.Button("預設", "set:default"), telegram.Button("精簡", "set:compact"), telegram.Button("完整", "set:full")}})
	case "set":
		if change("telegram.format", arg) {
			show("已設定回應格式為"+labels[arg], nil)
		}
	case "/verbose", "toggle":
		if action == "toggle" && !change("verbose", !c.Verbose) {
			return
		}
		state, toggle := "關閉", "開啟"
		if c.Verbose {
			state, toggle = toggle, state
		}
		show("開啟後，機器人工作結果會回傳到對話中，包含爬蟲的過程、過濾的結果、以及通知的結果。\n目前狀態："+state, telegram.Keyboard{{telegram.Button(toggle, "toggle")}})
	case "/favorite", "favorites":
		offset, _ := strconv.Atoi(arg)
		text, k := a.favorites(offset)
		if photo != "" {
			// Telegram cannot turn a photo message back into a plain text menu.
			if _, err := a.bot.Message(ctx, chat, 0, "", text, k); err != nil {
				telegramLog.warn("reply_failed", "無法返回最愛清單", "error", err)
				return
			}
			if err := a.bot.Call(ctx, "deleteMessage", telegram.Fields{"chat_id": chat, "message_id": id}, nil); err != nil {
				telegramLog.warn("cleanup_failed", "無法移除舊的最愛詳情", "error", err)
			}
			return
		}
		show(text, k)
	case "hl":
		lid, tail, _ := strings.Cut(arg, ":")
		mode, page, _ := strings.Cut(tail, ":")
		offset, _ := strconv.Atoi(page)
		_, _, items, err := store.ListingState(a.db, lid, favoritePage != "")
		if err != nil {
			dbLog.warn("highlights_failed", "無法讀取亮點", "error", err)
			return
		}
		show(telegram.HighlightPage(lid, mode, items, offset))
	case "photos":
		if favoritePage == "" || id == 0 {
			return
		}
		lid, raw, explicit := strings.Cut(arg, ":")
		index, _ := strconv.Atoi(raw)
		l, err := store.Load(a.db, lid)
		if err != nil || index < 0 || index >= len(l.Photos) {
			return
		}
		if explicit || photo == "" {
			cover = l.Photos[index]
		}
		var nav []telegram.Fields
		for _, step := range []int{-1, 1} {
			next := index + step
			if next >= 0 && next < len(l.Photos) {
				label := "下一張"
				if step < 0 {
					label = "上一張"
				}
				nav = append(nav, telegram.Button(label, fmt.Sprintf("photos:%s:%d", lid, next)))
			}
		}
		k := telegram.Keyboard{}
		if len(nav) > 0 {
			k = append(k, nav)
		}
		k = append(k, []telegram.Fields{telegram.Button("返回物件", "view:"+lid+":cover")})
		show(fmt.Sprintf("🖼 %d/%d · %s", index+1, len(l.Photos), telegram.Clip(l.Title, 32)), k)
	case "add", "remove", "view", "price":
		lid, mode, _ := strings.Cut(arg, ":")
		l, e := store.Load(a.db, lid)
		if e != nil {
			show("物件資料已過保存期限", nil)
			return
		}
		if action == "price" {
			offset, _ := strconv.Atoi(mode)
			show(a.history(lid, c.Zone, offset))
			return
		}
		if action == "add" || action == "remove" {
			e = store.SetFavorite(a.db, lid, action == "add")
		}
		if e != nil {
			show("最愛更新失敗", nil)
			return
		}
		resetCover := mode == "cover"
		if resetCover {
			mode = ""
		}
		text, k := a.listingCard(l, search.First(mode, c.Telegram.Format), favoritePage != "")
		if favoritePage != "" && len(l.Photos) > 0 {
			if photo == "" || resetCover {
				cover = l.Photos[0]
			}
			if row := a.favoritePhotos(chat, l); len(row) > 0 {
				k = append(k, row)
			}
		}
		show(text, k)
	}
}

func (a *app) progressReporter(ctx context.Context, reply, msg int64) func(run, text string) {
	var resume time.Time
	return func(run, text string) {
		if ctx.Err() != nil || time.Now().Before(resume) {
			return
		}
		id, err := a.bot.Message(ctx, reply, msg, "", text, nil)
		if err != nil {
			telegramLog.warn("progress_failed", "無法更新進度", "run", run, "error", err)
			if api, ok := err.(telegram.APIError); ok && api.Retry > 0 {
				resume = time.Now().Add(time.Duration(api.Retry) * time.Second)
			}
			return
		}
		msg = id
	}
}

func (a *app) defaultReport(ctx context.Context) func(run, text string) {
	c := a.cfg.Load()
	if c.Verbose && c.Telegram.Chat != 0 {
		return a.progressReporter(ctx, c.Telegram.Chat, 0)
	}
	return nil
}

func (a *app) alertAdmins(ctx context.Context, msg string) {
	for id := range a.admins {
		if _, e := a.bot.Message(ctx, id, 0, "", msg, nil); e != nil {
			telegramLog.warn("admin_alert_failed", "無法通知管理者", "error", e)
		}
	}
}

type scrapePrompt struct{ chat, id, expires int64 }

// Only the Telegram adapter can turn a valid confirmation into an override.
func (a *app) handleUpdate(ctx context.Context, u telegram.Update, busy bool, pending *scrapePrompt) (scrapeOptions, bool) {
	var reply, msg int64
	cb := u.Callback
	if cb.ID != "" && a.admins[cb.From.ID] && (cb.Data == "scrape_now" || cb.Data == "scrape_cancel") {
		reply, msg = cb.Message.Chat.ID, cb.Message.ID
		answer := telegram.Fields{"callback_query_id": cb.ID}
		if msg == 0 || msg != pending.id || reply != pending.chat || time.Now().UnixMilli() >= pending.expires {
			answer["text"] = "確認已失效，請重新輸入 /scrape。"
			a.bot.Call(ctx, "answerCallbackQuery", answer, nil)
			return scrapeOptions{}, false
		}
		pending.id = 0
		a.bot.Call(ctx, "answerCallbackQuery", answer, nil)
		if cb.Data == "scrape_cancel" {
			a.bot.Message(ctx, reply, msg, "", "已取消本次爬取。", nil)
			return scrapeOptions{}, false
		}
		return scrapeOptions{manual: true, confirmed: true, report: a.progressReporter(ctx, reply, msg)}, true
	}
	cmd, _, _ := strings.Cut(strings.TrimSpace(u.Message.Text), "@")
	if cmd != "/scrape" || !a.admins[u.Message.From.ID] || u.Message.Chat.ID == 0 {
		a.handle(ctx, u)
		return scrapeOptions{}, false
	}
	reply = u.Message.Chat.ID
	telegramLog.info("command", "收到 Telegram 指令", "command", "/scrape", "busy", busy)

	if busy {
		a.mu.Lock()
		latest := a.progress
		a.mu.Unlock()
		a.bot.Message(ctx, reply, 0, "", search.First(latest, "正在爬取，請稍候。"), nil)
		return scrapeOptions{}, false
	}
	c := a.cfg.Load()
	if c.Telegram.Chat != 0 {
		limit, err := a.source.Cooldown(time.Now())
		if err != nil {
			dbLog.warn("throttle_failed", "讀取冷卻時間失敗", "error", err)
			a.bot.Message(ctx, reply, 0, "", "無法讀取冷卻時間，請稍後再試。", nil)
			return scrapeOptions{}, false
		}
		if limit.CanConfirm {
			until := time.UnixMilli(limit.Until).In(c.Zone).Format(time.DateTime)
			keys := telegram.Keyboard{{telegram.Button("✅ 立即執行", "scrape_now"), telegram.Button("❌ 取消", "scrape_cancel")}}
			id, err := a.bot.Message(ctx, reply, 0, "", "冷卻至 "+until+"，是否立即爬取？", keys)
			if err != nil {
				telegramLog.warn("confirm_failed", "無法送出爬取確認", "error", err)
			} else {
				*pending = scrapePrompt{reply, id, limit.Until}
			}
			return scrapeOptions{}, false
		}
	}

	return scrapeOptions{manual: true, report: a.progressReporter(ctx, reply, 0)}, true
}
