package search

import (
	"fmt"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// PreferenceOptions accepts a plain list as shorthand for include.
type PreferenceOptions Selection

func (o *PreferenceOptions) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind == yaml.SequenceNode {
		return n.Decode(&o.Include)
	}
	// Node.Decode does not inherit KnownFields from the outer decoder.
	if n.Kind != yaml.MappingNode {
		return fmt.Errorf("line %d 偏好須為清單或 include/exclude 物件", n.Line)
	}
	for i := 0; i < len(n.Content); i += 2 {
		key := n.Content[i]
		if key.Value != "include" && key.Value != "exclude" {
			return fmt.Errorf("line %d 偏好只接受 include 或 exclude", key.Line)
		}
	}
	if err := n.Decode((*Selection)(o)); err != nil {
		return err
	}
	if len(o.Include)+len(o.Exclude) == 0 {
		return fmt.Errorf("line %d 偏好至少需要一個選項", n.Line)
	}
	return nil
}

func (o PreferenceOptions) all() []string { return slices.Concat(o.Include, o.Exclude) }

// A set is a list of independent preferences, never a query predicate.
type PreferenceSet struct {
	Facilities, Features, Tags, Poster   PreferenceOptions
	Building                             PreferenceOptions `yaml:"building_type"`
	Rent                                 PreferenceOptions `yaml:"rent_includes"`
	Price, Ping, Floor, Rooms, Bathrooms Bounds
}

type preference struct {
	group, field, value, label string
	negative                   bool
	bounds                     Bounds
}

type Highlight struct {
	Group  string `json:"group"`
	Label  string `json:"label"`
	Actual string `json:"actual,omitempty"`
}

type PreferenceResult struct {
	Highlight
	State string `json:"state"`
}

const (
	Matched   = "matched"
	Unmatched = "unmatched"
	Unknown   = "unknown"
)

func (p PreferenceSet) compile(name string) ([]preference, error) {
	if strings.TrimSpace(name) == "" || strings.ContainsAny(name, "\r\n") {
		return nil, fmt.Errorf("preferences 名稱須為非空單行文字")
	}
	r := Condition{
		Features: Required{Required: p.Features.all()}, Rent: p.Rent.all(),
		Poster: Selection(p.Poster), Building: Selection(p.Building),
		Price: p.Price, Ping: p.Ping, Floor: p.Floor, Rooms: p.Rooms, Bathrooms: p.Bathrooms,
	}
	if err := r.validate(); err != nil {
		return nil, err
	}
	var out []preference
	for _, set := range []struct {
		field, prefix, negativePrefix string
		options                       PreferenceOptions
	}{
		{"設備", "", "無", PreferenceOptions{equipment(p.Facilities.Include), equipment(p.Facilities.Exclude)}},
		{"特色", "", "無此特色：", p.Features},
		{"標籤", "", "無此標籤：", p.Tags},
		{"租金包含", "含", "不含", p.Rent},
		{"刊登者", "", "非", p.Poster},
		{"建物型態", "", "非", p.Building},
	} {
		for _, v := range set.options.Exclude {
			if slices.Contains(set.options.Include, v) {
				return nil, fmt.Errorf("%s %q 同時指定 include 和 exclude", set.field, v)
			}
		}
		for i, values := range [][]string{set.options.Include, set.options.Exclude} {
			prefix := set.prefix
			if i == 1 {
				prefix = set.negativePrefix
			}
			for _, v := range values {
				if strings.TrimSpace(v) == "" || strings.ContainsAny(v, "\r\n") {
					return nil, fmt.Errorf("%s 選項須為非空單行文字", set.field)
				}
				out = append(out, preference{group: name, field: set.field, value: v, label: prefix + v, negative: i == 1})
			}
		}
	}
	for _, item := range []struct {
		field string
		b     Bounds
	}{{"月租", p.Price}, {"坪數", p.Ping}, {"樓層", p.Floor}, {"房數", p.Rooms}, {"衛浴數", p.Bathrooms}} {
		b := item.b
		if b == (Bounds{}) {
			continue
		}
		label := item.field
		if b.Min != nil {
			label += fmt.Sprintf(" ≥ %d", *b.Min)
		}
		if b.Max != nil {
			label += fmt.Sprintf(" ≤ %d", *b.Max)
		}
		out = append(out, preference{group: name, field: item.field, bounds: b, label: label})
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("至少需要一項加分條件")
	}
	return out, nil
}

func (c *Config) validatePreferences() error {
	for name, set := range c.Preferences {
		rules, err := set.compile(name)
		if err != nil {
			return fmt.Errorf("preferences.%s: %w", name, err)
		}
		if c.compiled == nil {
			c.compiled = make(map[string][]preference)
		}
		c.compiled[name] = rules
	}
	check := func(path string, refs []string) error {
		for _, name := range refs {
			if _, ok := c.compiled[name]; !ok {
				return fmt.Errorf("%s.preferences 找不到 %q", path, name)
			}
		}
		return nil
	}
	for i, s := range c.Search {
		if err := check(fmt.Sprintf("search[%d]", i), s.Condition.Preferences); err != nil {
			return err
		}
	}
	for name, r := range c.Filters {
		if err := check("filters."+name, r.Preferences); err != nil {
			return err
		}
	}
	return nil
}

func (p preference) redundant(rules []Condition) bool {
	var hard Bounds
	for _, r := range rules {
		v := p.value
		switch p.field {
		case "設備":
			if slices.Contains(equipment(r.Facilities.Required), v) || slices.Contains(equipment(r.Facilities.Exclude), v) {
				return true
			}
		case "特色", "標籤":
			for _, list := range [][]string{r.Features.Required, r.Features.Exclude, r.Tags.Required, r.Tags.Exclude} {
				if slices.Contains(list, v) {
					return true
				}
			}
			if (v == "社會住宅" && slices.Contains(r.Features.Required, "非社會住宅")) || (v == "非社會住宅" && slices.Contains(r.Features.Required, "社會住宅")) {
				return true
			}
			if v == "屋主直租" && (len(r.Poster.Include) == 1 || !r.Poster.ok("屋主")) {
				return true
			}
		case "租金包含":
			if slices.Contains(r.Rent, v) {
				return true
			}
		case "刊登者", "建物型態":
			s := r.Poster
			if p.field == "建物型態" {
				s = r.Building
			}
			if !s.ok(v) || len(s.Include) == 1 {
				return true
			}
			if p.field == "刊登者" && slices.Contains(r.Features.Required, "屋主直租") {
				return true
			}
		case "月租":
			hard.intersect(r.Price)
		case "坪數":
			hard.intersect(r.Ping)
		case "樓層":
			hard.intersect(r.Floor)
		case "房數":
			hard.intersect(r.Rooms)
		case "衛浴數":
			hard.intersect(r.Bathrooms)
		}
	}
	if p.bounds == (Bounds{}) {
		return false
	}
	common := hard
	common.intersect(p.bounds)
	return !common.valid() || p.bounds.covers(hard)
}

func (b Bounds) covers(other Bounds) bool {
	return (b.Min == nil || other.Min != nil && *b.Min <= *other.Min) &&
		(b.Max == nil || other.Max != nil && *b.Max >= *other.Max)
}

func (b *Branch) compilePreferences(c *Config) {
	for _, r := range b.Rules {
		for _, name := range r.Preferences {
			for i := range c.compiled[name] {
				p := &c.compiled[name][i]
				if p.redundant(b.Rules) {
					if !slices.Contains(b.skipped, p.label) {
						b.skipped = append(b.skipped, p.label)
					}
					continue
				}
				if !slices.ContainsFunc(b.preferences, func(other *preference) bool { return p.field == other.field && p.label == other.label }) {
					b.preferences = append(b.preferences, p)
				}
			}
		}
	}
}

func evidence(yes, no bool) string {
	if yes == no {
		return Unknown
	}
	if no {
		return Unmatched
	}
	return Matched
}

func (p preference) match(l Listing, f Facts) (string, string) {
	state, actual := p.observe(l, f)
	if p.negative {
		switch state {
		case Matched:
			state = Unmatched
		case Unmatched:
			state = Matched
		}
	}
	return state, actual
}

func (p preference) observe(l Listing, f Facts) (string, string) {
	v := p.value
	var n float64
	switch p.field {
	case "設備":
		return evidence(slices.Contains(f.Facilities, v), slices.Contains(f.Missing, v)), ""
	case "標籤":
		found := slices.Contains(l.Tags, v)
		return evidence(found, !found && l.CompleteTags), ""
	case "特色":
		return featureEvidence(v, l, f), ""
	case "租金包含":
		got := l.Info[v]
		no := strings.Contains(got, "另計") || strings.Contains(got, "不含") || strings.Contains(got, "未含") || strings.Contains(got, "不包含")
		yes := slices.Contains([]string{"含", "已含", "包含", "租金含", "含租金", "已包含", "租金內含", "內含", "租金已含", "含租金內"}, got) || slices.Contains(l.Tags, "含"+v)
		for _, fee := range strings.FieldsFunc(l.Info["租金含"], func(r rune) bool { return strings.ContainsRune("、，, /；;", r) }) {
			if fee == v {
				yes = true
			}
		}
		return evidence(yes, no), got
	case "刊登者", "建物型態":
		x := f.Poster
		if p.field == "建物型態" {
			x = f.Building
			if _, ok := OptionCode("shape", "", x); !ok {
				return Unknown, x
			}
		}
		return evidence(x == v, x != "" && x != v), x
	case "月租":
		n = float64(l.Rent)
	case "坪數":
		n = f.Ping
	case "樓層":
		n = f.Floor
	case "房數":
		n = f.Rooms
	case "衛浴數":
		n = f.Bathrooms
	}
	if n == 0 {
		return Unknown, ""
	}
	return evidence(p.bounds.allows(n), !p.bounds.allows(n)), fmt.Sprint(n)
}

// Optional rules need affirmative evidence. An unfamiliar detail value can
// pass a hard filter without being evidence for a highlight.
func featureEvidence(v string, l Listing, f Facts) string {
	yes := slices.Contains(l.Tags, v)
	switch v {
	case "屋主直租":
		return evidence(yes || f.Poster == "屋主", f.Poster != "" && f.Poster != "屋主")
	case "社會住宅", "非社會住宅":
		opposite := "社會住宅"
		if v == opposite {
			opposite = "非社會住宅"
		}
		return evidence(yes, slices.Contains(l.Tags, opposite))
	case "免服務費":
		fee := l.Info["服務費"]
		free := strings.HasPrefix(fee, "免") || strings.HasPrefix(fee, "不收")
		return evidence(yes || free, !free && (strings.Contains(fee, "收取") || strings.Contains(fee, "個月")))
	case "有陽台", "有汽車位", "有機車位", "有戶外窗", "垃圾代收", "有電梯", "可開伙", "可養寵物":
		got := strings.TrimSpace(l.Info[strings.TrimPrefix(strings.TrimPrefix(v, "有"), "可")])
		no := slices.Contains([]string{"無", "沒有", "否", "0", "不可", "不提供"}, got) || strings.Contains(got, "禁止") || strings.HasPrefix(got, "不可")
		yes = yes || slices.Contains([]string{"有", "可", "可以", "是", "提供", v}, got)
		if !strings.HasPrefix(v, "可") {
			count := strings.TrimSuffix(got, "個")
			yes = yes || IsDigits(count) && strings.Trim(count, "0") != ""
		}
		return evidence(yes, no)
	}
	return evidence(yes, false)
}

func (p preference) key() string {
	if p.bounds != (Bounds{}) {
		return p.field
	}
	if p.label == "屋主直租" {
		return "屋主"
	}
	return p.label
}

// Combine only accepted branches. A strictly narrower matching interval
// replaces a broader one; ties retain the first reference.
func (ev *Evaluation) addPreferences(branches []Branch, l Listing, f Facts) {
	var chosen []*preference
	// Requests are sorted by URL, but highlight priority follows YAML references.
	var order []int
	for i, b := range branches {
		if len(b.preferences) > 0 && len(ev.Results[i].Rejected) == 0 {
			order = append(order, i)
		}
	}
	slices.SortStableFunc(order, func(i, j int) int { return branches[i].order - branches[j].order })
	for _, i := range order {
		v := &ev.Results[i]
		b := branches[i]
		v.Preferences = make([]PreferenceResult, 0, len(b.preferences))
		for _, p := range b.preferences {
			state, actual := p.match(l, f)
			h := Highlight{Group: p.group, Label: p.label, Actual: actual}
			v.Preferences = append(v.Preferences, PreferenceResult{h, state})
			if state != Matched {
				continue
			}
			j := slices.IndexFunc(chosen, func(old *preference) bool { return old.key() == p.key() })
			if j < 0 {
				chosen = append(chosen, p)
				ev.Highlights = append(ev.Highlights, h)
			} else if p.bounds != (Bounds{}) {
				old := chosen[j].bounds
				if old.covers(p.bounds) && !p.bounds.covers(old) {
					chosen[j] = p
					ev.Highlights[j] = h
				}
			}
		}
	}
}
