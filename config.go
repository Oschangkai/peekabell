package main

import (
	"bytes"

	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata"

	"github.com/robfig/cron/v3"
	"gopkg.in/yaml.v3"
)

//go:generate go run gen_catalog.go

type bounds struct{ Min, Max *int }

func (b bounds) valid() bool {
	return (b.Min == nil || *b.Min >= 0) && (b.Max == nil || *b.Max >= 0) && (b.Min == nil || b.Max == nil || *b.Min <= *b.Max)
}

func (b bounds) allows(x float64) bool {
	return x == 0 || (b.Min == nil || x >= float64(*b.Min)) && (b.Max == nil || x <= float64(*b.Max))
}

func (b *bounds) intersect(v bounds) {
	if v.Min != nil && (b.Min == nil || *v.Min > *b.Min) {
		b.Min = v.Min
	}
	if v.Max != nil && (b.Max == nil || *v.Max < *b.Max) {
		b.Max = v.Max
	}
}

type selection struct{ Include, Exclude []string }
type required struct{ Required, Excluded []string }
type location struct {
	Sections         []string
	School, Business string
	MRT              struct {
		Line     string
		Code     []string
		Distance int
	}
}

type condition struct {
	Region, Keywords                     string
	Location                             location
	Price, Rooms, Bathrooms, Ping, Floor bounds
	Kinds, Exclude, Notice, Fitment      []string
	Features, Facilities, Tags           required
	Building                             selection `yaml:"building_type"`
	Poster                               selection
	Rent                                 []string `yaml:"rent_includes"`
	Address                              bool     `yaml:"require_address"`
	Notes                                struct {
		Water, Electricity, Tenant string
		Lease                      int `yaml:"minimum_lease_months"`
	} `yaml:"rental_notes"`
	Excluded []string `yaml:"excluded_keywords"`
}

type refs struct {
	All []string `yaml:"all_of,omitempty"`
	Any []string `yaml:"any_of,omitempty"`
}

func (r *refs) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind == yaml.SequenceNode {
		return n.Decode(&r.Any)
	}
	for i := 0; i < len(n.Content); i += 2 {
		if !slices.Contains([]string{"all_of", "any_of"}, n.Content[i].Value) {
			return fmt.Errorf("line %d: filters 只接受 all_of 或 any_of", n.Line)
		}
	}
	type raw refs
	return n.Decode((*raw)(r))
}

type search struct {
	StrictSearch bool `yaml:"strict_search"`
	Name         string
	Condition    condition `yaml:",inline"`
	Filters      refs
}

type config struct {
	Database, Schedule, Timezone string
	ScrapeOnStartup              bool `yaml:"scrape_on_startup"`
	NotifyOnFirstScan            bool `yaml:"-"`
	Verbose                      bool
	Telegram                     struct {
		Chat   int64 `yaml:"chat_id"`
		Format string
	}
	Search  []search
	Filters map[string]condition
	zone    *time.Location
	timer   cron.Schedule
	plans   map[string][]branch
	raw     []byte
}

type branch struct {
	SearchIndex int
	Search      string
	Names       []string
	Rules       []condition
}

var formats = []string{"compact", "default", "full"}
var parser = cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow)

func schedule(expr string) (cron.Schedule, error) {
	if len(strings.Fields(expr)) != 5 || strings.Contains(expr, "=") {
		return nil, errors.New("請使用五欄 cron")
	}
	return parser.Parse(expr)
}

func parseConfig(raw []byte) (*config, error) {
	c := &config{Schedule: defaultSchedule, NotifyOnFirstScan: true, raw: raw, plans: map[string][]branch{}}
	c.Telegram.Format = "default"
	d := yaml.NewDecoder(bytes.NewReader(raw))
	d.KnownFields(true)
	// Keep the legacy enum out of the runtime configuration.
	file := struct {
		Settings *config `yaml:",inline"`
		Notify   *bool   `yaml:"notify_on_first_scan"`
		Legacy   *string `yaml:"initial_scan"`
	}{Settings: c}
	if err := d.Decode(&file); err != nil {
		// yaml.TypeError may quote an input value. Keep the location, never the value.
		var typed *yaml.TypeError
		if errors.As(err, &typed) && len(typed.Errors) > 0 {
			line, _, _ := strings.Cut(typed.Errors[0], ":")
			return nil, fmt.Errorf("%s 欄位、型別或重複鍵有誤", line)
		}
		return nil, err
	}
	if d.Decode(new(any)) != io.EOF {
		return nil, errors.New("僅接受單一 YAML 文件")
	}
	if strings.ContainsAny(c.Database, "?#") || strings.TrimSpace(c.Database) == "" || strings.HasPrefix(c.Database, "file:") || c.Database == ":memory:" {
		return nil, errors.New("database 請填寫檔案路徑")
	}
	if info, e := os.Stat(c.Database); e == nil && info.IsDir() {
		return nil, errors.New("database 不可為目錄")
	}
	if file.Legacy != nil {
		if file.Notify != nil {
			return nil, errors.New("initial_scan 與 notify_on_first_scan 不可同時設定")
		}
		if *file.Legacy != "notify" && *file.Legacy != "baseline" {
			return nil, errors.New("initial_scan 請填 notify 或 baseline")
		}
		c.NotifyOnFirstScan = *file.Legacy == "notify"
	} else if file.Notify != nil {
		c.NotifyOnFirstScan = *file.Notify
	}
	if !slices.Contains(formats, c.Telegram.Format) {
		return nil, errors.New("telegram.format 請填 compact、default 或 full")
	}
	var err error
	if c.zone, err = time.LoadLocation(c.Timezone); err != nil || c.Timezone == "" {
		return nil, errors.New("timezone 請填有效時區")
	}
	if c.Schedule != defaultSchedule {
		if c.timer, err = schedule(c.Schedule); err != nil || c.timer.Next(time.Now().In(c.zone)).IsZero() {
			return nil, errors.New("schedule 請填五欄 cron 或 " + defaultSchedule)
		}
	}
	if len(c.Search) == 0 {
		return nil, errors.New("search 至少需要一筆搜尋")
	}
	for name, r := range c.Filters {
		if name == "" {
			return nil, errors.New("filters 名稱不可空白")
		}
		if err := r.validate(); err != nil {
			return nil, fmt.Errorf("filters.%s: %w", name, err)
		}
	}
	for i, s := range c.Search {
		name := strings.TrimSpace(s.Name)
		if strings.ContainsAny(name, "\r\n") || s.Name != "" && name == "" {
			return nil, fmt.Errorf("search[%d].name 請填入單行搜尋名稱", i)
		}
		if err := s.Condition.validate(); err != nil {
			return nil, fmt.Errorf("search[%d]: %w", i, err)
		}
		for j := 0; j < max(1, len(s.Filters.Any)); j++ {
			b := branch{SearchIndex: i, Search: name, Names: slices.Clone(s.Filters.All), Rules: []condition{s.Condition}}
			if len(s.Filters.Any) > 0 {
				b.Names = append(b.Names, s.Filters.Any[j])
			}
			for _, name := range b.Names {
				r, ok := c.Filters[name]
				if !ok {
					return nil, fmt.Errorf("search[%d].filters 找不到 %q", i, name)
				}
				b.Rules = append(b.Rules, r)
			}
			qs, e := b.queries(s.StrictSearch)
			if e != nil {
				return nil, fmt.Errorf("search[%d] %v: %w", i, b.Names, e)
			}
			for _, q := range qs {
				c.plans[q] = append(c.plans[q], b)
			}
		}
	}
	return c, nil
}

func (r condition) validate() error {
	if len(r.Kinds) > 1 || r.Notes.Lease < 0 {
		return errors.New("kinds 限單選，租期不可為負")
	}
	for _, b := range []bounds{r.Rooms, r.Price, r.Bathrooms, r.Ping, r.Floor} {
		if !b.valid() {
			return errors.New("數值範圍須非負且 min ≤ max")
		}
	}
	for key, values := range map[string][]string{"kind": r.Kinds, "other": r.Features.Required, "priceadd": r.Rent, "shape": slices.Concat(r.Building.Include, r.Building.Exclude), "notice": r.Notice, "fitment": r.Fitment, "exclude": r.Exclude} {
		for _, v := range values {
			if _, ok := optionCode(key, "", v); !ok {
				return fmt.Errorf("%s 找不到選項 %q", key, v)
			}
		}
	}
	if _, ok := optionCode("region", "", r.Region); r.Region != "" && !ok {
		return fmt.Errorf("未知 region %q", r.Region)
	}
	for _, v := range slices.Concat(r.Poster.Include, r.Poster.Exclude) {
		if !slices.Contains([]string{"屋主", "代理人", "仲介"}, v) {
			return fmt.Errorf("poster 找不到身分 %q", v)
		}
	}
	for _, v := range slices.Concat(r.Excluded, r.Tags.Required, r.Tags.Excluded, r.Facilities.Required, r.Facilities.Excluded) {
		if strings.TrimSpace(v) == "" {
			return errors.New("條件不可含空白選項")
		}
	}
	for _, pair := range []required{r.Tags, {equipment(r.Facilities.Required), equipment(r.Facilities.Excluded)}, r.Features} {
		for _, v := range pair.Required {
			if slices.Contains(pair.Excluded, v) {
				return fmt.Errorf("%q 同時要求和排除", v)
			}
		}
	}
	return nil
}

// Only send positive options known to the catalog. Keep every rule for local checks.
func (b branch) strictOptions(visit func(param, name, code string)) {
	add := func(field, param string, names []string) {
		for _, name := range names {
			if field == "option" {
				name = "有" + strings.TrimPrefix(name, "有")
			}
			if code, ok := optionCode(field, "", name); ok && code != "" {
				visit(param, name, code)
			}
		}
	}
	for _, r := range b.Rules {
		add("option", "option", r.Facilities.Required)
		add("other", "other", r.Features.Required)
		add("priceadd", "priceadd", r.Rent)
		add("shape", "shape", r.Building.Include)
		add("notice", "multiNotice", r.Notice)
		add("fitment", "fitment", r.Fitment)
	}
}

func (b branch) addStrictOptions(q url.Values) {
	values := map[string][]string{}
	b.strictOptions(func(param, _, code string) { values[param] = append(values[param], code) })
	for key, codes := range values {
		slices.Sort(codes)
		q.Set(key, strings.Join(slices.Compact(codes), ","))
	}
}

func (b branch) queries(strict bool) ([]string, error) {
	q := url.Values{}
	var price, ping, floor, rooms, baths bounds
	var loc location
	for _, r := range b.Rules {
		for _, v := range r.Exclude {
			code, _ := optionCode("exclude", "", v)
			q.Set(code, "1")
		}
		price.intersect(r.Price)
		ping.intersect(r.Ping)
		floor.intersect(r.Floor)
		rooms.intersect(r.Rooms)
		baths.intersect(r.Bathrooms)
		for k, v := range map[string]string{"region": r.Region, "keywords": r.Keywords, "kind": strings.Join(r.Kinds, "")} {
			if v == "" {
				continue
			}
			if k != "keywords" {
				v, _ = optionCode(k, "", v)
			}
			if k == "region" {
				k = "regionid"
			}
			if q.Has(k) && q.Get(k) != v {
				return nil, fmt.Errorf("%s 條件衝突", k)
			}
			q.Set(k, v)
		}
		l := r.Location
		if len(l.Sections) > 0 || l.Business != "" || l.School != "" || l.MRT.Line != "" || len(l.MRT.Code) > 0 || l.MRT.Distance != 0 {
			if len(loc.Sections) > 0 || loc.Business != "" || loc.School != "" || loc.MRT.Line != "" || loc.MRT.Distance != 0 || len(loc.MRT.Code) > 0 {
				return nil, errors.New("location 請合併在同一處")
			}
			loc = l
		}
	}
	for _, r := range b.Rules {
		for _, other := range b.Rules {
			if overlap(equipment(r.Facilities.Required), equipment(other.Facilities.Excluded)) || overlap(r.Tags.Required, other.Tags.Excluded) || overlap(r.Features.Required, other.Features.Excluded) {
				return nil, errors.New("必備與排除條件衝突")
			}
		}
	}
	if !q.Has("regionid") {
		return nil, errors.New("缺少 region")
	}
	for _, r := range b.Rules {
		switch q.Get("kind") {
		case "1", "24":
			if len(r.Notice) > 0 {
				return nil, errors.New("此類型沒有 notice")
			}
		case "2", "3", "4":
			if rooms != (bounds{}) || baths != (bounds{}) {
				return nil, errors.New("套房或雅房不能指定 rooms、bathrooms")
			}
		case "8":
			if rooms != (bounds{}) || baths != (bounds{}) || floor != (bounds{}) || len(r.Notice)+len(r.Fitment)+len(r.Features.Required)+len(r.Building.Include)+len(r.Exclude)+len(r.Facilities.Required) > 0 {
				return nil, errors.New("車位僅支援租金、租金含及坪數")
			}
		}
		if slices.Contains(r.Features.Required, "有戶外窗") && !slices.Contains([]string{"2", "3", "4"}, q.Get("kind")) {
			return nil, errors.New("有戶外窗僅適用套房或雅房")
		}
		if slices.Contains(r.Building.Include, "農舍") && q.Get("kind") != "24" {
			return nil, errors.New("農舍須選其他類型")
		}
	}
	if !price.valid() || !ping.valid() || !floor.valid() || !rooms.valid() || !baths.valid() {
		return nil, errors.New("範圍沒有交集")
	}
	number := func(n *int) string {
		if n == nil {
			return ""
		}
		return strconv.Itoa(*n)
	}
	for k, v := range map[string]bounds{"rentprice": price, "area": ping, "floor": floor} {
		if v != (bounds{}) {
			sep := ","
			if k == "floor" {
				sep = "_"
			}
			q.Set(k, number(v.Min)+sep+number(v.Max))
		}
	}
	for k, v := range map[string]bounds{"multiRoom": rooms, "multiToilet": baths} {
		if v == (bounds{}) {
			continue
		}
		var ids []string
		for i := 1; i <= 4; i++ {
			if !v.allows(float64(i)) && !(i == 4 && v.Min != nil && *v.Min > 4) {
				continue
			}
			id := strconv.Itoa(i)
			if k == "multiToilet" && i == 4 {
				id = "4_"
			}
			ids = append(ids, id)
		}
		if len(ids) > 0 {
			q.Set(k, strings.Join(ids, ","))
		}
	}
	if strict {
		b.addStrictOptions(q)
	}
	region := q.Get("regionid")
	lookup := func(key, parent string, names ...string) ([]string, error) {
		var ids []string
		for _, name := range names {
			codes, ok := optionCode(key, parent, name)
			if !ok {
				return nil, fmt.Errorf("location.%s 找不到 %q", key, name)
			}
			for code := range strings.SplitSeq(codes, ",") {
				ids = append(ids, code)
			}
		}
		return ids, nil
	}
	n := 0
	for _, set := range []bool{len(loc.Sections) > 0, loc.Business != "", loc.School != "", loc.MRT.Line != ""} {
		if set {
			n++
		}
	}
	if n > 1 || loc.MRT.Line == "" && (loc.MRT.Distance != 0 || len(loc.MRT.Code) > 0) {
		return nil, errors.New("location 位置互斥，捷運須指定路線")
	}
	switch {
	case len(loc.Sections) > 0 || loc.Business != "":
		key, size := "sectionid", 5
		ids, err := lookup("section", region, loc.Sections...)
		if loc.Business != "" {
			key, size = "busness", 1
			q.Set("searchtype", "2")
			ids, err = lookup("shopping", region, loc.Business)
		}
		if err != nil {
			return nil, err
		}
		var result []string
		for part := range slices.Chunk(ids, size) {
			q.Set(key, strings.Join(part, ","))
			result = append(result, q.Encode())
		}
		return result, nil
	case loc.School != "":
		ids, e := lookup("school", region, loc.School)
		if e != nil {
			return nil, e
		}
		q.Set("school", ids[0])
		q.Set("searchtype", "3")
	case loc.MRT.Line != "":
		line, e := lookup("metro", "", loc.MRT.Line)
		if e != nil {
			return nil, e
		}
		ids, e := lookup("station", line[0], loc.MRT.Code...)
		if e != nil {
			return nil, e
		}
		dist := loc.MRT.Distance
		if dist == 0 {
			dist = 1000
		}
		if !slices.Contains([]int{500, 1000, 1500, 2000}, dist) {
			return nil, errors.New("location.mrt.distance 無效")
		}
		q.Set("mrt_distance", strconv.Itoa(dist))
		q.Set("mrtline", line[0])
		q.Set("searchtype", "4")
		if len(ids) > 0 {
			q.Set("mrtcoods", strings.Join(ids, ","))
		}
	}
	return []string{q.Encode()}, nil
}

// Update only the Telegram-controlled fields. Preserve comments and refuse
// to overwrite an operator's edits made since startup.
func (c *config) change(key string, value any) (*config, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(c.raw, &doc); err != nil {
		return nil, err
	}
	root := doc.Content[0]
	for part := range strings.SplitSeq(key, ".") {
		var child *yaml.Node
		for i := 0; i < len(root.Content); i += 2 {
			if root.Content[i].Value == part {
				child = root.Content[i+1]
				break
			}
		}
		if root.Kind != yaml.MappingNode {
			return nil, fmt.Errorf("%s 請使用 YAML 對應表", part)
		}
		if child == nil {
			child = &yaml.Node{Kind: yaml.MappingNode}
			root.Content = append(root.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: part}, child)
		}
		root = child
	}
	if err := root.Encode(value); err != nil {
		return nil, err
	}
	raw, err := yaml.Marshal(&doc)
	if err != nil {
		return nil, err
	}
	next, err := parseConfig(raw)
	if err != nil {
		return nil, err
	}
	disk, err := os.ReadFile("config.yaml")
	if err != nil || !bytes.Equal(disk, c.raw) {
		return nil, errors.New("設定已變更，請重新啟動")
	}
	f, err := os.CreateTemp(".", ".config-*")
	if err != nil {
		return nil, err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(raw)
	if err = errors.Join(err, f.Close()); err != nil {
		return nil, err
	}
	return next, os.Rename(f.Name(), "config.yaml")
}
