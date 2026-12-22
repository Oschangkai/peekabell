package search

import (
	"os"
	"slices"
	"strings"
	"testing"
)

const preferenceConfig = `database: test.db
timezone: Asia/Taipei
search:
  - name: 新店
    region: 新北市
    preferences: [共用]
    strict_search: true
    merge_search: true
    filters: {all_of: [基本], any_of: [A, B]}
filters:
  基本:
    facilities: {required: [冰箱], exclude: [電視]}
    preferences: [共用]
  A:
    price: {max: 43000}
    preferences: [省錢]
  B:
    price: {min: 35000}
    preferences: [大房]
preferences:
  共用:
    facilities: [冰箱, 有電視, 有天然瓦斯, 洗衣機]
    features: [有陽台, 可養寵物]
    price: {max: 35000}
  省錢:
    facilities: [天然瓦斯]
    price: {max: 30000}
  大房:
    features: [有電梯]
`

func TestPreferences(t *testing.T) {
	c, err := Parse([]byte(preferenceConfig))
	must(t, err)
	stripped := strings.NewReplacer("    preferences: [共用]\n", "", "    preferences: [省錢]\n", "", "    preferences: [大房]\n", "").Replace(preferenceConfig)
	base, err := Parse([]byte(strings.Split(stripped, "\npreferences:")[0]))
	must(t, err)
	if !slices.Equal(c.QueryOrder(), base.QueryOrder()) || len(c.Plans) != 1 {
		t.Fatal(Plan(c))
	}
	q := c.QueryOrder()[0]
	branches := c.Plans[q]
	if !strings.Contains(Plan(c), "略過加分") || !strings.Contains(Plan(c), "省錢｜月租 ≤ 30000") || !strings.Contains(c.RulesText, "preferences:") {
		t.Fatal(Plan(c))
	}
	l := Listing{Rent: 28000, Detail: Detail{Provided: []string{"天然瓦斯", "冰箱"}, Missing: []string{"洗衣機"}, Info: map[string]string{"陽台": "有", "電梯": "有", "養寵物": "需討論"}}}
	_, pre := Preliminary(l, branches)
	if len(pre.Highlights) != 0 {
		t.Fatal(pre)
	}
	groups, ev := Evaluate(l, branches, "detail")
	if !slices.Equal(groups["新店"], []string{"A", "基本"}) || len(ev.Results[1].Preferences) != 0 {
		t.Fatal(groups, ev)
	}
	want := []Highlight{{"共用", "天然瓦斯", ""}, {"共用", "有陽台", ""}, {"省錢", "月租 ≤ 30000", "28000"}}
	if !slices.Equal(ev.Highlights, want) {
		t.Fatal(ev.Highlights)
	}
	for i, s := range []string{Matched, Unmatched, Matched, Unknown, Matched, Matched} {
		if ev.Results[0].Preferences[i].State != s {
			t.Fatal(ev.Results[0])
		}
	}
	l.Rent = 35000
	_, ev = Evaluate(l, branches, "cache")
	if len(ev.Highlights) != 4 {
		t.Fatal(ev.Highlights)
	}
	l.Missing = append(l.Missing, "冰箱")
	groups, ev = Evaluate(l, branches, "detail")
	if len(groups) != 0 || len(ev.Highlights) != 0 {
		t.Fatal(groups, ev)
	}
}

func TestPreferenceEvidence(t *testing.T) {
	raw := `database: test.db
timezone: Asia/Taipei
search:
  - {region: 新北市, preferences: [生活]}
preferences:
  生活:
    features: [可養寵物, 有電梯]
    tags: [近公園]
    poster: [屋主]
    building_type: [電梯大樓]
    rent_includes: [管理費]
    floor: {min: 3}
    rooms: {min: 2}
    bathrooms: {min: 2}
    ping: {min: 30}
`
	c, err := Parse([]byte(raw))
	must(t, err)
	b := c.Plans[c.QueryOrder()[0]]
	l := Listing{Detail: Detail{Info: map[string]string{"養寵物": "不可", "電梯": "未說明", "管理費": "另計"}}}
	groups, ev := Evaluate(l, b, "detail")
	if len(groups) != 1 || len(ev.Highlights) != 0 {
		t.Fatal(ev)
	}
	l.Summary = Summary{Building: "電梯大樓", Layout: "2房2衛", Floor: "3F/5F", Area: "30坪", Poster: "屋主林先生", Tags: []string{"近公園", "有電梯", "可養寵物"}}
	l.Info = map[string]string{"租金含": "水費、管理費"}
	_, ev = Evaluate(l, b, "detail")
	if len(ev.Highlights) != 10 {
		t.Fatal(ev)
	}
	for _, invalid := range []string{
		strings.Replace(raw, "[生活]", "[不存在]", 1),
		strings.Replace(raw, "[生活]", "{any_of: [生活]}", 1),
		strings.Replace(raw, "[屋主]", "[房仲公司]", 1),
		strings.Replace(raw, "min: 30", "min: 30, max: 10", 1),
		strings.Replace(raw, "tags:", "unknown:", 1),
		raw + "filters:\n  未用: {preferences: [不存在]}\n",
	} {
		if _, err := Parse([]byte(invalid)); err == nil {
			t.Fatal(invalid)
		}
	}
}

func TestSettingsSnapshot(t *testing.T) {
	t.Chdir(t.TempDir())
	must(t, os.WriteFile("config.yaml", []byte("# note\n"+preferenceConfig), 0600))
	c, err := LoadConfig()
	must(t, err)
	next := c
	for _, op := range []struct {
		key   string
		value any
	}{{"schedule", "0 9 * * *"}, {"telegram.chat_id", int64(-55)}, {"telegram.format", "full"}, {"verbose", true}} {
		next, err = next.Change(op.key, op.value)
		must(t, err)
	}
	q := c.QueryOrder()[0]
	if c.Verbose || !next.Verbose || c.Timer != nil || next.Timer == nil || &c.Plans[q][0] != &next.Plans[q][0] || next.RulesText != c.RulesText {
		t.Fatal("snapshot changed or recompiled")
	}
	saved, err := LoadConfig()
	must(t, err)
	if !strings.Contains(string(saved.Raw), "# note") || saved.Telegram.Chat != -55 || saved.Telegram.Format != "full" || !saved.Verbose || Plan(saved) != Plan(next) {
		t.Fatal(string(saved.Raw))
	}
	must(t, os.WriteFile("config.yaml", []byte("external edit"), 0600))
	if _, err := next.Change("verbose", false); err == nil {
		t.Fatal("overwrote external edit")
	}
}

func TestPreferenceDirections(t *testing.T) {
	const raw = `database: test.db
timezone: Asia/Taipei
search:
  - {region: 新北市, preferences: [生活], strict_search: true}
preferences:
  生活:
    facilities: {include: [冷氣], exclude: [有電視]}
    features: {exclude: [可養寵物]}
    tags: {exclude: [近公園]}
    poster: {exclude: [仲介]}
    building_type: {exclude: [電梯大樓]}
    rent_includes: {exclude: [管理費]}
`
	c, err := Parse([]byte(raw))
	must(t, err)
	if !strings.Contains(Plan(c), "生活｜無電視") || !strings.Contains(Plan(c), "生活｜不含管理費") {
		t.Fatal(Plan(c))
	}
	b := c.Plans[c.QueryOrder()[0]]
	check := func(l Listing, want string) {
		t.Helper()
		groups, ev := Evaluate(l, b, "detail")
		if len(groups) != 1 || len(ev.Results[0].Preferences) != 7 {
			t.Fatal(ev)
		}
		for _, r := range ev.Results[0].Preferences {
			if r.State != want {
				t.Errorf("%s got %s, want %s", r.Label, r.State, want)
			}
		}
		n := 0
		if want == Matched {
			n = 7
		}
		if len(ev.Highlights) != n {
			t.Fatal(ev.Highlights)
		}
	}
	check(Listing{Summary: Summary{Building: "未說明"}}, Unknown)
	check(Listing{Summary: Summary{Poster: "屋主", Building: "公寓"}, Detail: Detail{Provided: []string{"有冷氣"}, Missing: []string{"電視"}, CompleteTags: true, Info: map[string]string{"養寵物": "不可", "管理費": "另計"}}}, Matched)
	check(Listing{Summary: Summary{Poster: "仲介", Building: "電梯大樓", Tags: []string{"近公園", "可養寵物"}}, Detail: Detail{Provided: []string{"電視"}, Missing: []string{"冷氣"}, Info: map[string]string{"管理費": "已含"}}}, Unmatched)
	for _, bad := range []string{"{excluded: [電視]}", "{include: [有電視], exclude: [電視]}", "{exclude: []}", "{exclude: 電視}", "{exclude: [電視], exclude: [冷氣]}"} {
		if _, err := Parse([]byte(strings.Replace(raw, "{include: [冷氣], exclude: [有電視]}", bad, 1))); err == nil {
			t.Error(bad)
		}
	}
}
