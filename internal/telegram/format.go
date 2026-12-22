package telegram

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"

	"gopkg.in/yaml.v3"

	"github.com/Oschangkai/peekabell/internal/search"
)

// Alternate plain and inline-code parts. Telegram offsets count UTF-16
// units, so an emoji in a chat title can advance the offset by two.
func InlineCode(parts ...string) (string, []Fields) {
	var entities []Fields
	offset := 0
	for i, part := range parts {
		n := len(utf16.Encode([]rune(part)))
		if i%2 == 1 && n > 0 {
			entities = append(entities, Fields{"type": "code", "offset": offset, "length": n})
		}
		offset += n
	}
	return strings.Join(parts, ""), entities
}

// Render decoded values so names retain their Unicode characters and
// configuration comments stay private.
func WriteRules(out *strings.Builder, node *yaml.Node, indent string) {
	if node.Kind == yaml.AliasNode {
		out.WriteString("*" + node.Value + "\n")
		return
	}
	if node.Kind == yaml.ScalarNode {
		out.WriteString(node.Value + "\n")
		return
	}
	for i := 0; i < len(node.Content); i++ {
		label := "-"
		if node.Kind == yaml.MappingNode {
			label = node.Content[i].Value + ":"
			i++
		}
		child := node.Content[i]
		out.WriteString(indent + label)
		if child.Kind == yaml.MappingNode || child.Kind == yaml.SequenceNode {
			out.WriteByte('\n')
		} else {
			out.WriteByte(' ')
		}
		WriteRules(out, child, indent+"  ")
	}
}

// Paginate before calculating the quote so Telegram never receives an
// entity extending beyond the text it is attached to.
func QuotedRules(text string, page int) (string, Keyboard, Fields) {
	if text == "" {
		text = "尚無搜尋條件"
	}
	var pages []string
	for len(text) > 0 {
		units, cut, lineEnd := 0, len(text), 0
		for i, r := range text {
			units += utf16.RuneLen(r)
			if units > 3900 {
				cut = i
				if lineEnd > 0 {
					cut = lineEnd
				}
				break
			}
			if r == '\n' {
				lineEnd = i + 1
			}
		}
		pages = append(pages, strings.TrimRight(text[:cut], "\n"))
		text = text[cut:]
	}
	page = max(0, min(page, len(pages)-1))
	var buttons []Fields
	if page > 0 {
		buttons = append(buttons, Button("上一頁", fmt.Sprintf("rules:%d", page-1)))
	}
	buttons = append(buttons, Button("返回", "menu"))
	if page+1 < len(pages) {
		buttons = append(buttons, Button("下一頁", fmt.Sprintf("rules:%d", page+1)))
	}
	body := pages[page]
	return body, Keyboard{buttons}, Fields{"type": "expandable_blockquote", "offset": 0, "length": len(utf16.Encode([]rune(body)))}
}

func Money(n int) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

func joinPresent(sep string, values ...string) string {
	var parts []string
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			parts = append(parts, v)
		}
	}
	return strings.Join(parts, sep)
}

func MatchHeading(groups search.Matches) string {
	if len(groups) == 0 {
		return "找到符合條件的結果"
	}
	var lines []string
	for _, name := range slices.Sorted(maps.Keys(groups)) {
		prefix := "找到"
		if name != "" {
			prefix += " " + name + " "
		}
		suffix := "符合條件的結果"
		if filters := groups[name]; len(filters) > 0 {
			suffix = "符合篩選 " + strings.Join(filters, "、") + " 的結果"
		}
		lines = append(lines, prefix+suffix)
	}
	return strings.Join(lines, "\n")
}

func ListingText(l search.Listing, format string, groups search.Matches) string {
	heading := MatchHeading(groups)
	price := "租金未提供"
	if l.Rent > 0 {
		price = Money(l.Rent) + "元/月"
	}
	layout := joinPresent(" · ", l.Layout, l.Area, l.Floor)
	if format == "compact" {
		if l.Rent > 0 {
			price = "$" + Money(l.Rent)
		}
		location := l.Region + l.Section
		if location != "" {
			location = "[" + location + "]"
		}
		return joinPresent("\n\n", heading, joinPresent("\n", joinPresent(" ", location, layout), joinPresent(" · ", price, l.Address)), l.URL)
	}
	full := format == "full"
	var lines []string
	line := func(prefix, value string) {
		if strings.TrimSpace(value) != "" {
			lines = append(lines, prefix+value)
		}
	}
	location := joinPresent(" ", l.Region, l.Section)
	if full {
		line("💰 ", price)
		line("📍 ", location)
		line("🗺 ", l.Address)
		line("🏘 社區：", l.Community)
		if slices.Contains(l.Tags, "優選好屋") {
			line("⭐ ", "優選物件")
		}
	} else {
		line("📍 ", location)
		line("💰 ", price)
	}
	line("🏢 ", joinPresent(" · ", l.Kind, layout))
	if !full {
		line("🗺 ", l.Address)
	}
	line("🛗 電梯：", l.Info["電梯"])
	group := func(title string, keys []string) {
		started := false
		for _, key := range keys {
			if value := l.Info[key]; value != "" {
				if !started {
					lines = append(lines, title)
					started = true
				}
				line("  • "+key+"：", value)
			}
		}
	}
	fees := []string{"水費", "押金", "電費", "服務費", "管理費", "租金含", "車位租金"}
	notes := []string{"最短租期", "身份要求", "可遷入日", "養寵物", "開伙", "性別要求"}
	if full {
		line("🚇 ", l.Transit)
		line("🏷 ", strings.Join(l.Tags, "、"))
		basic := []string{"產權登記", "法定用途", "可使用坪數", "權狀坪數", "屋齡", "建物坪數", "陽台", "裝潢程度"}
		for _, key := range slices.Sorted(maps.Keys(l.Info)) {
			if key != "" && key != "電梯" && key != "租金" && !slices.Contains(basic, key) && !slices.Contains(fees, key) && !slices.Contains(notes, key) {
				basic = append(basic, key)
			}
		}
		group("📐 基礎資料", basic)
	}
	group("💵 房屋價格", fees)
	group("📋 租住說明", notes)
	line("🛋 提供設備：", strings.Join(l.Provided, "、"))
	line("🚫 未提供設備：", strings.Join(l.Missing, "、"))
	if full {
		poster := l.Poster
		if l.Company != "" {
			poster += "（" + l.Company + "）"
		}
		line("👤 ", poster)
		views := l.Views
		if search.IsDigits(views) {
			views = "昨日" + views + "人瀏覽"
		}
		line("🕒 ", joinPresent(" ・ ", l.Updated, views))
		return joinPresent("\n\n", heading, strings.Join(lines, "\n"), l.URL)
	}
	return joinPresent("\n\n", joinPresent("\n", heading, l.URL), strings.Join(lines, "\n"))
}
