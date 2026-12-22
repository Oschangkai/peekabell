package main

import (
	"os"
	"strings"
	"testing"

	"github.com/Oschangkai/peekabell/internal/search"
)

func TestScrapePlan(t *testing.T) {
	const raw = `database: test.db
timezone: Asia/Taipei
search:
  - name: 通勤
    region: 新北市
    location:
      mrt: {line: 板南線, code: [板橋]}
    price: {min: 10000, max: 30000}
    filters: {all_of: [共同], any_of: [A, B]}
filters:
  共同: {excluded_keywords: [短租]}
  A: {facilities: {required: [冰箱, 衣櫃]}}
  B: {facilities: {required: [冷氣], excluded: [電視]}}
`
	for _, strict := range []bool{false, true} {
		data := raw
		if strict {
			data = strings.Replace(raw, "region:", "strict_search: true\n    region:", 1)
		}
		c, err := search.Parse([]byte(data))
		must(t, err)
		text := search.Plan(c)
		if text != search.Plan(c) {
			t.Fatal("unstable plan")
		}
		for _, want := range []string{"搜尋：新北市｜板南線 → 板橋，1000 公尺內｜月租 10000～30000", "月租 10000～30000", "通勤 ／ 共同 ＋ A", "共同 ＋ B", "- 排除關鍵字：短租", "- 排除設備：電視", "- 必備設備：冰箱、衣櫃"} {
			if !strings.Contains(text, want) {
				t.Fatalf("missing %s in %s", want, text)
			}
		}
		if strict {
			if !strings.Contains(text, "查詢 1/2｜通勤 ／ 共同 ＋ ") || !strings.Contains(text, "（strict_search=true）\n搜尋：") || !strings.Contains(text, "&firstRow=0\n離線過濾：\n- ") || len(c.Plans) != 2 || !strings.Contains(text, "option=cold") || !strings.Contains(text, "option=icebox") {
				t.Fatal(text)
			}
		} else if strings.Count(text, "離線過濾：通勤") != 2 || strings.Count(text, "參數：") != 1 || len(c.Plans) != 1 || strings.Contains(text, "option=") {
			t.Fatal(text)
		}
		for _, line := range strings.Split(text, "\n") {
			if strings.HasPrefix(line, "搜尋：") && (strings.Contains(line, "衣櫃") || strings.Contains(line, "電視") || strict != strings.Contains(line, "有")) {
				t.Fatal(line)
			}
		}
		for q := range c.Plans {
			if strings.Count(text, q+"&firstRow=0") != 1 {
				t.Fatal(text)
			}
		}
	}
}

func TestPlanCLI(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("TELEGRAM_BOT_TOKEN_FILE", "missing")
	raw := []byte("database: test.db\ntimezone: Asia/Taipei\nsearch:\n  - region: 新北市\n    location:\n      sections: [板橋區, 新莊區, 土城區, 三重區, 中和區, 新店區]\n")
	must(t, os.WriteFile("config.yaml", raw, 0600))
	must(t, execute(t.Context(), []string{"plan"}))
	entries, err := os.ReadDir(".")
	must(t, err)
	if len(entries) != 1 {
		t.Fatal(entries)
	}
	c, err := search.Parse(raw)
	must(t, err)
	text := search.Plan(c)
	if len(c.Plans) != 2 || strings.Count(text, "板橋區") != 1 || strings.Count(text, "新店區") != 1 {
		t.Fatal(text)
	}
	must(t, os.WriteFile("config.yaml", []byte("search: []"), 0600))
	if execute(t.Context(), []string{"plan"}) == nil {
		t.Fatal("invalid config accepted")
	}
}
