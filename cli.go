package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/gofrs/flock"

	"github.com/Oschangkai/peekabell/internal/nest"
	"github.com/Oschangkai/peekabell/internal/search"
	"github.com/Oschangkai/peekabell/internal/store"
	"github.com/Oschangkai/peekabell/internal/telegram"
)

func secret(key string) (string, error) {
	if p := os.Getenv(key + "_FILE"); p != "" {
		b, e := os.ReadFile(p)
		if e != nil {
			return "", fmt.Errorf("無法讀取 %s_FILE", key)
		}
		return strings.TrimSpace(string(b)), nil
	}
	return strings.TrimSpace(os.Getenv(key)), nil
}

func parseAdmins(raw string) (map[int64]bool, error) {
	admins := make(map[int64]bool)
	for line := range strings.Lines(raw) {
		if strings.TrimSpace(line) == "" {
			continue
		}
		for part := range strings.SplitSeq(line, ",") {
			id, err := strconv.ParseInt(strings.TrimSpace(part), 10, 64)
			if err != nil || id <= 0 {
				return nil, errors.New("TELEGRAM_ALLOWED_USER_ID 無效，請以逗號或換行分隔正整數 ID")
			}
			admins[id] = true
		}
	}
	return admins, nil
}

func execute(ctx context.Context, args []string) error {
	mode := strings.Join(args, " ")
	if len(args) > 0 && args[0] == "explain" {
		if len(args) != 2 || !validListingID(args[1]) {
			return errors.New("用法：peekabell explain <物件 ID>")
		}
		mode = "explain"
	}
	switch mode {
	case "", "explain", "check", "plan", "scrape", "--id-only", "-id-only":
	case "--help", "-h":
		fmt.Println("peekabell [check | plan | scrape | explain <ID> | --id-only]")
		return nil
	default:
		return errors.New("用法：peekabell [check | plan | scrape | explain <ID> | --id-only]")
	}
	appLog.info("started", "Peekabell 啟動", "mode", search.First(mode, "serve"))
	defer appLog.info("stopped", "Peekabell 結束")
	a := &app{start: time.Now()}
	offline := mode == "check" || mode == "plan" || mode == "explain"
	if !offline {
		token, e := secret("TELEGRAM_BOT_TOKEN")
		if e != nil {
			return e
		}
		if token == "" {
			return errors.New("請設定 TELEGRAM_BOT_TOKEN 或 TELEGRAM_BOT_TOKEN_FILE")
		}
		a.bot = telegram.Bot{URL: "https://api.telegram.org/bot" + token + "/", HTTP: &http.Client{Timeout: 40 * time.Second}}
		if strings.HasSuffix(mode, "id-only") {
			telegramLog.info("id_only", "僅啟用 /id")
			return a.serve(ctx)
		}
		id, e := secret("TELEGRAM_ALLOWED_USER_ID")
		if e != nil {
			return e
		}
		a.admins, e = parseAdmins(id)
		if e != nil {
			return e
		}
		if len(a.admins) == 0 {
			if mode == "scrape" {
				return errors.New("請先設定管理者")
			}
			telegramLog.info("id_only", "僅啟用 /id")
			return a.serve(ctx)
		}
	}
	raw, err := os.ReadFile("config.yaml")
	var c *search.Config
	if err == nil {
		c, err = search.Parse(raw)
	}
	if err != nil {
		configLog.failure("invalid", "設定檢查失敗", "error", err)
		if !offline {
			msg := "config.yaml 檢查失敗，請執行 peekabell check。"
			msg += "\n" + err.Error()
			a.alertAdmins(ctx, msg)
		}
		return fmt.Errorf("config.yaml: %w", err)
	}
	configLog.info("validated", "設定檢查通過", "queries", len(c.Plans), "bound", c.Telegram.Chat != 0, "verbose", c.Verbose)
	if mode == "plan" {
		fmt.Print(search.Plan(c))
		return nil
	}
	if mode == "check" {
		fmt.Printf("設定有效，共 %d 組查詢\n", len(c.Plans))
		return nil
	}
	a.cfg.Store(c)
	if mode == "explain" {
		return explainLocal(c, args[1])
	}
	if mode == "scrape" && c.Telegram.Chat == 0 {
		return errors.New("請先 /bind")
	}
	lock := flock.New(c.Database + ".lock")
	ok, err := lock.TryLock()
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("此資料庫已有程序執行中")
	}
	defer lock.Unlock()
	a.db, err = sql.Open("sqlite", c.Database)
	if err != nil {
		return err
	}
	defer a.db.Close()
	if err = store.Initialize(a.db); err != nil {
		dbLog.failure("init_failed", "資料庫初始化失敗", "error", err)
		return err
	}
	dbLog.info("ready", "資料庫已就緒")
	base := strings.TrimRight(search.First(os.Getenv("NEST_BASE_URL"), "https://rent."+nest.Domain), "/")
	bff := search.First(os.Getenv("NEST_BFF_URL"), "https://bff-house."+nest.Domain+"/v3/web/rent/list")
	if !nest.ValidEndpoint(base) || !nest.ValidEndpoint(bff) {
		return errors.New("Nest 網址無效")
	}
	a.source = nest.Client{DB: a.db, HTTP: &http.Client{Timeout: 25 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, Base: base, BFF: bff}
	if mode == "scrape" {
		if err = a.runScrape(ctx, scrapeOptions{manual: true, report: a.defaultReport(ctx)}); err != nil {
			return err
		}
		return a.drain(ctx)
	}
	return a.serve(ctx)
}
