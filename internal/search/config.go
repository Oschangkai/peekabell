package search

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"
	_ "time/tzdata"

	"github.com/robfig/cron/v3"
	"gopkg.in/yaml.v3"
)

type Bounds struct{ Min, Max *int }

func (b Bounds) valid() bool {
	return (b.Min == nil || *b.Min >= 0) && (b.Max == nil || *b.Max >= 0) && (b.Min == nil || b.Max == nil || *b.Min <= *b.Max)
}

func (b Bounds) allows(x float64) bool {
	return x == 0 || (b.Min == nil || x >= float64(*b.Min)) && (b.Max == nil || x <= float64(*b.Max))
}

func (b *Bounds) intersect(v Bounds) {
	if v.Min != nil && (b.Min == nil || *v.Min > *b.Min) {
		b.Min = v.Min
	}
	if v.Max != nil && (b.Max == nil || *v.Max < *b.Max) {
		b.Max = v.Max
	}
}

type Selection struct{ Include, Exclude []string }
type Required struct{ Required, Excluded []string }
type location struct {
	Sections         []string
	School, Business string
	MRT              struct {
		Line     string
		Code     []string
		Distance int
	}
}

type Condition struct {
	Region, Keywords                     string
	Location                             location
	Price, Rooms, Bathrooms, Ping, Floor Bounds
	Kinds, Exclude, Notice, Fitment      []string
	Features, Facilities, Tags           Required
	Building                             Selection `yaml:"building_type"`
	Poster                               Selection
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

type Search struct {
	MergeSearch  bool `yaml:"merge_search"`
	StrictSearch bool `yaml:"strict_search"`
	Name         string
	Condition    Condition `yaml:",inline"`
	Filters      refs
}

type Config struct {
	Database, Schedule, Timezone string
	ScrapeOnStartup              bool `yaml:"scrape_on_startup"`
	NotifyOnFirstScan            bool `yaml:"-"`
	Verbose                      bool
	Telegram                     struct {
		Chat   int64 `yaml:"chat_id"`
		Format string
	}
	Search  []Search
	Filters map[string]Condition

	Zone  *time.Location      `yaml:"-"`
	Timer cron.Schedule       `yaml:"-"`
	Plans map[string][]Branch `yaml:"-"`
	Raw   []byte              `yaml:"-"`
}

type Branch struct {
	SearchIndex int
	Search      string
	Names       []string
	Rules       []Condition
}

var Formats = []string{"compact", "default", "full"}
var parser = cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow)

func ParseSchedule(expr string) (cron.Schedule, error) {
	if len(strings.Fields(expr)) != 5 || strings.Contains(expr, "=") {
		return nil, errors.New("請使用五欄 cron")
	}
	return parser.Parse(expr)
}

func Parse(raw []byte) (*Config, error) {
	c := &Config{Schedule: DefaultSchedule, NotifyOnFirstScan: true, Raw: raw, Plans: map[string][]Branch{}}
	c.Telegram.Format = "default"
	d := yaml.NewDecoder(bytes.NewReader(raw))
	d.KnownFields(true)
	// Keep the legacy enum out of the runtime configuration.
	file := struct {
		Settings *Config `yaml:",inline"`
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
	if !slices.Contains(Formats, c.Telegram.Format) {
		return nil, errors.New("telegram.format 請填 compact、default 或 full")
	}
	var err error
	if c.Zone, err = time.LoadLocation(c.Timezone); err != nil || c.Timezone == "" {
		return nil, errors.New("timezone 請填有效時區")
	}
	if c.Schedule != DefaultSchedule {
		if c.Timer, err = ParseSchedule(c.Schedule); err != nil || c.Timer.Next(time.Now().In(c.Zone)).IsZero() {
			return nil, errors.New("schedule 請填五欄 cron 或 " + DefaultSchedule)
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
	if err := c.compileQueries(); err != nil {
		return nil, err
	}
	return c, nil
}

func (r Condition) validate() error {
	if len(r.Kinds) > 1 || r.Notes.Lease < 0 {
		return errors.New("kinds 限單選，租期不可為負")
	}
	for _, b := range []Bounds{r.Rooms, r.Price, r.Bathrooms, r.Ping, r.Floor} {
		if !b.valid() {
			return errors.New("數值範圍須非負且 min ≤ max")
		}
	}
	for key, values := range map[string][]string{"kind": r.Kinds, "other": r.Features.Required, "priceadd": r.Rent, "shape": slices.Concat(r.Building.Include, r.Building.Exclude), "notice": r.Notice, "fitment": r.Fitment, "exclude": r.Exclude} {
		for _, v := range values {
			if _, ok := OptionCode(key, "", v); !ok {
				return fmt.Errorf("%s 找不到選項 %q", key, v)
			}
		}
	}
	if _, ok := OptionCode("region", "", r.Region); r.Region != "" && !ok {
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
	for _, pair := range []Required{r.Tags, {equipment(r.Facilities.Required), equipment(r.Facilities.Excluded)}, r.Features} {
		for _, v := range pair.Required {
			if slices.Contains(pair.Excluded, v) {
				return fmt.Errorf("%q 同時要求和排除", v)
			}
		}
	}
	return nil
}

// Update only the Telegram-controlled fields. Preserve comments and refuse
// to overwrite an operator's edits made since startup.
func (c *Config) Change(key string, value any) (*Config, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(c.Raw, &doc); err != nil {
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
	next, err := Parse(raw)
	if err != nil {
		return nil, err
	}
	disk, err := os.ReadFile("config.yaml")
	if err != nil || !bytes.Equal(disk, c.Raw) {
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

const DefaultSchedule = "@every 30m"

func (c *Config) NextScrape(now time.Time) time.Time {
	if c.Telegram.Chat == 0 {
		return time.Time{}
	}
	if c.Timer == nil {
		return now.Add(RoundGap)
	}
	return c.Timer.Next(now.In(c.Zone))
}

const PageSize = 30
const MinGapSeconds, MaxGapSeconds = 2, 13
const RoundGap = 30 * time.Minute
