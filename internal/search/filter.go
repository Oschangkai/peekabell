package search

import (
	"fmt"
	"slices"
	"strings"
)

func (s Selection) ok(x string) bool {
	return x == "" || !slices.Contains(s.Exclude, x) && (len(s.Include) == 0 || slices.Contains(s.Include, x))
}

func overlap(a, b []string) bool {
	for _, v := range a {
		if slices.Contains(b, v) {
			return true
		}
	}
	return false
}

func equipment(a []string) []string {
	v := slices.Clone(a)
	for i, s := range v {
		v[i] = strings.TrimPrefix(s, "有")
	}
	return v
}

type Evaluation struct {
	Highlights []Highlight `json:"highlights,omitempty"`
	Stage      string      `json:"stage"`
	Results    []verdict   `json:"results"`
}

type verdict struct {
	Preferences []PreferenceResult `json:"preferences,omitempty"`
	Search      string             `json:"search"`
	Filters     []string           `json:"filters,omitempty"`
	Rejected    []string           `json:"rejected,omitempty"`
	Unknown     []string           `json:"unknown,omitempty"`
}

func (v *verdict) check(rejected, unknown bool, rule, actual string) {
	if rejected {
		if actual != "" {
			rule += "（實際：" + actual + "）"
		}
		if !slices.Contains(v.Rejected, rule) {
			v.Rejected = append(v.Rejected, rule)
		}
	} else if unknown && !slices.Contains(v.Unknown, rule) {
		v.Unknown = append(v.Unknown, rule)
	}
}

func (v *verdict) number(label string, b Bounds, x float64) {
	if b == (Bounds{}) || x != 0 && b.allows(x) {
		return
	}
	if b.Min != nil {
		label += fmt.Sprintf(" ≥ %d", *b.Min)
	}
	if b.Max != nil {
		label += fmt.Sprintf(" ≤ %d", *b.Max)
	}
	v.check(!b.allows(x), x == 0, label, fmt.Sprint(x))
}

func (v *verdict) category(label string, s Selection, x string) {
	if len(s.Include)+len(s.Exclude) == 0 || x != "" && s.ok(x) {
		return
	}
	if len(s.Include) > 0 {
		label += " 限 " + strings.Join(s.Include, "、")
	}
	if len(s.Exclude) > 0 {
		label += " 排除 " + strings.Join(s.Exclude, "、")
	}
	v.check(!s.ok(x), x == "", label, x)
}

var normalizeFee = strings.NewReplacer("臺", "台", "計費", "", "繳費", "")

func (r Condition) Matches(l Listing, f Facts) bool {
	var v verdict
	r.evaluate(l, f, &v)
	return len(v.Rejected) == 0
}

func (r Condition) evaluate(l Listing, f Facts, out *verdict) {
	check := out.check
	out.number("月租", r.Price, float64(l.Rent))
	out.number("坪數", r.Ping, f.Ping)
	out.number("樓層", r.Floor, f.Floor)
	out.number("房數", r.Rooms, f.Rooms)
	out.number("衛浴數", r.Bathrooms, f.Bathrooms)
	out.category("刊登者", r.Poster, f.Poster)
	out.category("建物型態", r.Building, f.Building)
	out.category("裝潢程度", Selection{Include: r.Fitment}, l.Info["裝潢程度"])
	out.category("性別要求", Selection{Include: r.Notice}, l.Info["性別要求"])
	for _, tag := range r.Tags.Required {
		absent := !slices.Contains(l.Tags, tag)
		check(absent && l.CompleteTags, absent, "必備標籤 "+tag, "未列出")
	}
	for _, tag := range r.Tags.Excluded {
		check(slices.Contains(l.Tags, tag), !l.CompleteTags, "排除標籤 "+tag, "")
	}
	for _, tag := range r.Features.Excluded {
		check(slices.Contains(l.Tags, tag), !l.CompleteTags, "排除特色 "+tag, "")
	}
	if len(r.Facilities.Required)+len(r.Facilities.Excluded) > 0 {
		provided, missing := f.Facilities, f.Missing
		for _, item := range equipment(r.Facilities.Required) {
			check(slices.Contains(missing, item), !slices.Contains(provided, item), "必備設備 "+item, "未提供")
		}
		for _, item := range equipment(r.Facilities.Excluded) {
			check(slices.Contains(provided, item), !slices.Contains(missing, item), "排除設備 "+item, "有提供")
		}
	}
	if r.Address {
		check(strings.Contains(l.Address, "未揭露") || strings.Contains(l.Address, "未公開"), l.Address == "", "需公開地址", "未公開")
	}
	for _, v := range r.Exclude {
		switch v {
		case "排除一樓":
			check(f.Floor == 1, f.Floor == 0, v, l.Floor)
		case "排除頂樓":
			check(f.Floor > 0 && f.Floor == f.Top, f.Floor == 0 || f.Top == 0, v, l.Floor)
		case "排除頂樓加蓋":
			check(strings.Contains(l.Floor, "頂樓加蓋"), l.Floor == "", v, l.Floor)
		}
	}
	if r.Notes.Lease > 0 {
		out.number("最短租期（月）", Bounds{Max: &r.Notes.Lease}, float64(f.Lease))
	}
	for _, pair := range [][2]string{{"水費", r.Notes.Water}, {"電費", r.Notes.Electricity}, {"身份要求", r.Notes.Tenant}} {
		k, want := pair[0], pair[1]
		if want != "" {
			got := l.Info[k]
			check(got != "" && normalizeFee.Replace(got) != normalizeFee.Replace(want), got == "", k+" "+want, got)
		}
	}
	for _, v := range r.Rent {
		got := l.Info[v]
		check(strings.Contains(got, "另計") || strings.Contains(got, "不含"), got == "", "租金含"+v, got)
	}
	for _, v := range r.Features.Required {
		switch v {
		case "非社會住宅", "社會住宅":
			opposite := "社會住宅"
			if v == opposite {
				opposite = "非社會住宅"
			}
			check(slices.Contains(l.Tags, opposite), !slices.Contains(l.Tags, v), v, opposite)
		case "屋主直租":
			check(f.Poster != "" && f.Poster != "屋主", f.Poster == "", v, f.Poster)
		case "有陽台", "有汽車位", "有機車位", "有戶外窗", "垃圾代收", "有電梯":
			got := l.Info[strings.TrimPrefix(v, "有")]
			check(slices.Contains([]string{"無", "沒有", "否"}, got) || v != "有電梯" && got == "0", got == "" && !slices.Contains(l.Tags, v), v, got)
		case "免服務費":
			fee := l.Info["服務費"]
			free := strings.Contains(fee, "免") || strings.Contains(fee, "不收")
			check(!free && (strings.Contains(fee, "收取") || strings.Contains(fee, "個月")), !free && !slices.Contains(l.Tags, v), v, fee)
		case "可開伙", "可養寵物":
			got := l.Info[strings.TrimPrefix(v, "可")]
			check(strings.Contains(got, "不可") || strings.Contains(got, "禁止"), got == "" && !slices.Contains(l.Tags, v), v, got)
		default:
			check(false, !slices.Contains(l.Tags, v), v, "")
		}
	}
	if len(r.Excluded) > 0 {
		values := []string{l.Title, l.Description, l.Company, l.Region, l.Section, l.Address, l.Community, l.Kind, l.Layout, l.Area, l.Floor, l.Building, l.Poster, l.Updated, l.Views, l.Transit}
		if l.Rent > 0 {
			values = append(values, fmt.Sprint(l.Rent))
		}
		for k, v := range l.Info {
			values = append(values, k, v)
		}
		values = slices.Concat(values, l.Tags, l.Provided, l.Missing)
		for _, bad := range r.Excluded {
			for _, value := range values {
				if strings.Contains(value, bad) {
					check(true, false, "命中排除關鍵字「"+bad+"」", "")
					break
				}
			}
		}
	}
}

// Empty search names preserve the original, unlabelled filter group.
type Matches map[string][]string

func Match(l Listing, branches []Branch) (bool, Matches) {
	groups, _ := Evaluate(l, branches, "list")
	return len(groups) > 0, groups
}

func Evaluate(l Listing, branches []Branch, stage string) (Matches, *Evaluation) {
	return evaluate(l, branches, stage, true)
}

// Preliminary filtering must not compute or affect highlights.
func Preliminary(l Listing, branches []Branch) (Matches, *Evaluation) {
	return evaluate(l, branches, "list", false)
}

func evaluate(l Listing, branches []Branch, stage string, final bool) (Matches, *Evaluation) {
	f := l.Facts()
	ev := &Evaluation{Stage: stage, Results: make([]verdict, len(branches))}
	var groups Matches
	for i, b := range branches {
		v := &ev.Results[i]
		v.Search, v.Filters = b.Search, b.Names
		for _, r := range b.Rules {
			r.evaluate(l, f, v)
		}
		if len(v.Rejected) > 0 {
			continue
		}
		if groups == nil {
			groups = make(Matches)
		}
		names, exists := groups[b.Search]
		if !exists {
			names = []string{}
		}
		for _, name := range b.Names {
			if !slices.Contains(names, name) {
				names = append(names, name)
			}
		}
		groups[b.Search] = names
	}
	for _, names := range groups {
		slices.Sort(names)
	}
	if final && len(groups) > 0 {
		ev.addPreferences(branches, l, f)
	}
	return groups, ev
}
