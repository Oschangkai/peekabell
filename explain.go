package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	"github.com/Oschangkai/peekabell/internal/search"
)

func validListingID(id string) bool { return len(id) <= 32 && digits.MatchString(id) }

func explainLocal(c *search.Config, id string) error {
	path, err := filepath.Abs(c.Database)
	if err != nil {
		return err
	}
	uri := url.URL{Scheme: "file", Path: filepath.ToSlash(path), RawQuery: "mode=ro&_pragma=busy_timeout(5000)"}
	db, err := sql.Open("sqlite", uri.String())
	if err != nil {
		return err
	}
	defer db.Close()
	body, err := explain(db, c.Zone, id)
	if err != nil {
		return err
	}
	fmt.Printf("物件 ID %s\n%s\n", id, body)
	return nil
}

func explain(db *sql.DB, zone *time.Location, id string) (string, error) {
	var title, raw, status string
	var seen, sent, retry int64
	var baseline, found bool
	err := db.QueryRow(`SELECT l.id IS NOT NULL,coalesce(l.title,''),coalesce(l.last_seen_at,0),
 coalesce(f.attributes,'{}'),coalesce(n.status,''),coalesce(n.sent_at,0),
 coalesce(n.retry_at,0),b.listing_id IS NOT NULL
 FROM (SELECT ? AS id) x
 LEFT JOIN listings l ON l.id=x.id
 LEFT JOIN listing_facts f ON f.listing_id=x.id
 LEFT JOIN notifications n ON n.listing_id=x.id
 LEFT JOIN baseline_ids b ON b.listing_id=x.id`, id).Scan(&found, &title, &seen, &raw, &status, &sent, &retry, &baseline)
	if err != nil {
		return "", err
	}
	var f search.Facts
	if err = json.Unmarshal([]byte(raw), &f); err != nil {
		return "", err
	}
	stamp := func(ms int64) string {
		if ms == 0 {
			return ""
		}
		return time.UnixMilli(ms).In(zone).Format("2006-01-02 15:04:05 MST")
	}
	var s strings.Builder
	if title != "" {
		fmt.Fprintln(&s, title)
	}
	if found {
		fmt.Fprintln(&s, "最近看見", stamp(seen))
	}
	switch status {
	case "sent":
		fmt.Fprintln(&s, "通知：已發送", stamp(sent))
	case "sending":
		fmt.Fprintln(&s, "通知：發送中")
	case "pending":
		fmt.Fprintln(&s, "通知：等待發送")
	case "failed":
		fmt.Fprintln(&s, "通知：發送失敗，下次重試", stamp(retry))
	default:
		if baseline {
			fmt.Fprintln(&s, "通知：首次掃描基準，不推播")
		} else {
			fmt.Fprintln(&s, "通知：尚無通知紀錄")
		}
	}
	ev := f.Evaluation
	if !found {
		return s.String() + "本機查無物件資料，可能未出現在搜尋結果或已清理，無法判定原因。", nil
	}
	if ev == nil {
		return s.String() + "尚無篩選紀錄，待下次比對後可查詢。", nil
	}
	stage := map[string]string{"list": "清單", "cache": "清單與快取詳情", "detail": "清單與最新詳情"}[ev.Stage]
	fmt.Fprintln(&s, "比對來源："+stage)
	for _, v := range ev.Results {
		label := search.First(v.Search, "未命名搜尋")
		if len(v.Filters) > 0 {
			label += " ／ " + strings.Join(v.Filters, "＋")
		}
		result := "符合"
		if len(v.Rejected) > 0 {
			result = "排除"
		}
		fmt.Fprintf(&s, "\n%s｜%s\n", label, result)
		for _, reason := range v.Rejected {
			fmt.Fprintln(&s, "❌", reason)
		}
		for _, rule := range v.Unknown {
			fmt.Fprintln(&s, "⚠️ 無法確認（不據此排除）", rule)
		}
	}
	return strings.TrimSpace(s.String()), nil
}

// Leave room for the ID and split at line boundaries when possible.
func explainParts(body string) []string {
	var parts []string
	r := []rune(body)
	for len(r) > 3800 {
		n := 3800
		for n > 0 && r[n-1] != '\n' {
			n--
		}
		if n == 0 {
			n = 3800
		}
		parts = append(parts, string(r[:n]))
		r = r[n:]
	}
	return append(parts, string(r))
}
