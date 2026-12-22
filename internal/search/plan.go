package search

import (
	"fmt"
	"net/url"
	"slices"
	"strings"
)

// Resolve only options present in this query, including split location batches.
func searchTerms(query string, b Branch) []string {
	q, _ := url.ParseQuery(query)
	var terms []string
	add := func(name string) {
		if name != "" && !slices.Contains(terms, name) {
			terms = append(terms, name)
		}
	}
	for _, r := range b.Rules {
		add(r.Region)
		if r.Keywords != "" {
			add(fmt.Sprintf("關鍵字 %q", r.Keywords))
		}
		for _, kind := range r.Kinds {
			add(kind)
		}
		loc := r.Location
		for _, name := range loc.Sections {
			code, _ := OptionCode("section", q.Get("regionid"), name)
			if slices.Contains(strings.Split(q.Get("sectionid"), ","), code) {
				add(name)
			}
		}
		add(loc.Business)
		add(loc.School)
		if loc.MRT.Line != "" {
			line := loc.MRT.Line
			if len(loc.MRT.Code) > 0 {
				line += " → " + strings.Join(loc.MRT.Code, "、")
			}
			add(line + "，" + q.Get("mrt_distance") + " 公尺內")
		}
		for _, x := range r.Exclude {
			add(x)
		}
	}
	for _, field := range [][2]string{{"rentprice", "月租"}, {"area", "坪數"}, {"floor", "樓層"}, {"multiRoom", "房數"}, {"multiToilet", "衛浴數"}} {
		if value := q.Get(field[0]); value != "" {
			if field[0] == "multiRoom" || field[0] == "multiToilet" {
				value = strings.ReplaceAll(value, "4_", "4+")
				if field[0] == "multiRoom" {
					value = strings.ReplaceAll(value, "4", "4+")
				}
			} else {
				low, high, _ := strings.Cut(strings.ReplaceAll(value, "_", ","), ",")
				switch {
				case low == "":
					value = "≤ " + high
				case high == "":
					value = "≥ " + low
				default:
					value = low + "～" + high
				}
			}
			add(field[1] + " " + value)
		}
	}
	b.strictOptions(func(param, name, code string) {
		if slices.Contains(strings.Split(q.Get(param), ","), code) {
			add(name)
		}
	})
	return terms
}

func localTerms(b Branch) []string {
	var labels []string
	values := make(map[string][]string)
	add := func(label string, items ...string) {
		for _, item := range items {
			if item == "" || slices.Contains(values[label], item) {
				continue
			}
			if len(values[label]) == 0 {
				labels = append(labels, label)
			}
			values[label] = append(values[label], item)
		}
	}
	var price, ping, floor, rooms, baths, lease Bounds
	for _, r := range b.Rules {
		add("必備設備", equipment(r.Facilities.Required)...)
		add("排除設備", equipment(r.Facilities.Excluded)...)
		add("必備特色", r.Features.Required...)
		add("排除特色", r.Features.Excluded...)
		add("必備標籤", r.Tags.Required...)
		add("排除標籤", r.Tags.Excluded...)
		add("租金包含", r.Rent...)
		add("排除關鍵字", r.Excluded...)
		add("樓層限制", r.Exclude...)
		if r.Address {
			add("地址", "需公開")
		}
		add("水費", r.Notes.Water)
		add("電費", r.Notes.Electricity)
		add("身份要求", r.Notes.Tenant)
		price.intersect(r.Price)
		ping.intersect(r.Ping)
		floor.intersect(r.Floor)
		rooms.intersect(r.Rooms)
		baths.intersect(r.Bathrooms)
		if r.Notes.Lease > 0 {
			lease.intersect(Bounds{Max: &r.Notes.Lease})
		}
		// Each list contains alternatives, while separate rules must all pass.
		for _, field := range []struct {
			label   string
			choices Selection
		}{
			{"刊登者", r.Poster}, {"建物型態", r.Building}, {"裝潢程度", Selection{Include: r.Fitment}}, {"性別要求", Selection{Include: r.Notice}},
		} {
			if len(field.choices.Include) > 0 {
				add(field.label, "限 "+strings.Join(field.choices.Include, " 或 "))
			}
			if len(field.choices.Exclude) > 0 {
				add(field.label, "排除 "+strings.Join(field.choices.Exclude, "、"))
			}
		}
	}
	for _, field := range []struct {
		label string
		limit Bounds
	}{
		{"月租", price}, {"坪數", ping}, {"樓層", floor}, {"房數", rooms}, {"衛浴數", baths}, {"最短租期（月）", lease},
	} {
		low, high := field.limit.Min, field.limit.Max
		switch {
		case low != nil && high != nil && *low == *high:
			add(field.label, fmt.Sprint(*low))
		case low != nil && high != nil:
			add(field.label, fmt.Sprintf("%d～%d", *low, *high))
		case low != nil:
			add(field.label, fmt.Sprintf("≥ %d", *low))
		case high != nil:
			add(field.label, fmt.Sprintf("≤ %d", *high))
		}
	}
	var lines []string
	for _, label := range labels {
		lines = append(lines, label+"："+strings.Join(values[label], "、"))
	}
	if len(lines) == 0 {
		return []string{"無額外條件"}
	}
	return lines
}

func (c *Config) planLabel(b Branch) string {
	name := First(b.Search, fmt.Sprintf("搜尋 #%d", b.SearchIndex+1))
	if len(b.Names) > 0 {
		name += " ／ " + strings.Join(b.Names, " ＋ ")
	}
	s := c.Search[b.SearchIndex]
	if s.MergeSearch {
		return fmt.Sprintf("%s（strict_search=%t，merge_search=true）", name, s.StrictSearch)
	}
	return fmt.Sprintf("%s（strict_search=%t）", name, s.StrictSearch)
}

func Plan(c *Config) string {
	var out strings.Builder
	fmt.Fprintf(&out, "離線搜尋計畫｜%d 筆搜尋，合併後 %d 組清單查詢\n", len(c.Search), len(c.Plans))
	fmt.Fprintf(&out, "排程 %s（%s） · 啟動搜尋 %t · 首輪通知 %t\n", c.Schedule, c.Timezone, c.ScrapeOnStartup, c.NotifyOnFirstScan)
	if c.Telegram.Chat == 0 {
		fmt.Fprintln(&out, "尚未綁定聊天室，需先 /bind 才能執行搜尋。")
	}
	for i, query := range c.QueryOrder() {
		branches := c.Plans[query]
		heading := c.planLabel(branches[0])
		if len(branches) > 1 {
			heading = fmt.Sprintf("%d 組方案共用", len(branches))
			b := branches[0]
			if c.Search[b.SearchIndex].MergeSearch && !slices.ContainsFunc(branches, func(other Branch) bool { return other.SearchIndex != b.SearchIndex }) {
				b.Names = nil
				heading = c.planLabel(b)
			}
		}
		fmt.Fprintf(&out, "\n查詢 %d/%d｜%s\n", i+1, len(c.Plans), heading)
		fmt.Fprintf(&out, "搜尋：%s\n", strings.Join(searchTerms(query, branches[0]), "｜"))
		fmt.Fprintf(&out, "參數：%s&firstRow=0\n", query)
		if len(branches) > 1 && c.Search[branches[0].SearchIndex].MergeSearch {
			fmt.Fprintf(&out, "合併：%d 組方案\n", len(branches))
		}
		for _, b := range branches {
			label := ""
			if len(branches) > 1 {
				label = c.planLabel(b)
			}
			fmt.Fprintf(&out, "離線過濾：%s\n", label)
			for _, term := range localTerms(b) {
				fmt.Fprintln(&out, "- "+term)
			}
			if len(b.preferences) > 0 {
				fmt.Fprintln(&out, "加分條件：")
				for _, p := range b.preferences {
					fmt.Fprintf(&out, "- %s｜%s\n", p.group, p.label)
				}
			}
			if len(b.skipped) > 0 {
				fmt.Fprintln(&out, "略過加分（已受篩選限制）："+strings.Join(b.skipped, "、"))
			}
		}
	}
	fmt.Fprintf(&out, "\n每次翻頁 firstRow 增加 %d，請求間隔隨機 %d～%d 秒。實際頁數、詳情請求數和符合筆數須等搜尋後才知道。\n", PageSize, MinGapSeconds, MaxGapSeconds)
	fmt.Fprintln(&out, "依物件 ID 去重，先比對清單，有可能符合才查詳情或沿用快取。任一方案通過即符合，未知條件不排除。")
	fmt.Fprintln(&out, "已通知或首輪略過的物件不重複推播。")
	return out.String()
}
