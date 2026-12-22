package main

import (
	"encoding/json"
	"errors"

	"io"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/PuerkitoBio/goquery"
)

type summary struct {
	Region, Section, Address, Community string
	Kind, Layout, Area, Floor, Building string
	Poster, Updated, Views, Transit     string
	Tags                                []string
}

type detail struct {
	Info                 map[string]string
	CompleteTags         bool
	Provided, Missing    []string
	Description, Company string
	Lat, Lng             float64
}

type listing struct {
	evaluation     *evaluation
	ID, Title, URL string
	Rent           int
	summary
	detail
	Photos         []string
	hasAlbum       bool
	Seen, DetailAt int64
}

func first(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func amount(s string) int {
	v, _ := strconv.Atoi(strings.TrimSpace(strings.TrimSuffix(strings.ReplaceAll(s, ",", ""), "元/月")))
	return max(0, v)
}

var digits = regexp.MustCompile("^[0-9]+$")

func page(r io.Reader, base string) ([]listing, int, error) {
	var p struct {
		Data struct {
			Total json.Number
			Items []map[string]any
		}
	}
	decoder := json.NewDecoder(r)
	decoder.UseNumber()
	if err := decoder.Decode(&p); err != nil {
		return nil, 0, err
	}
	total, err := strconv.Atoi(p.Data.Total.String())
	if err != nil || total < 0 || p.Data.Items == nil {
		return nil, 0, errors.New("清單格式不符")
	}
	var out []listing
	for _, m := range p.Data.Items {
		get := func(keys ...string) string {
			for _, k := range keys {
				switch x := m[k].(type) {
				case string:
					if x != "" {
						return x
					}
				case json.Number:
					return x.String()
				}
			}
			return ""
		}
		id := get("id")
		if !digits.MatchString(id) || len(id) > 32 {
			continue
		}
		l := listing{ID: id, Title: get("title", "name"), URL: base + "/" + id, Rent: amount(get("price", "rent"))}
		l.Region = get("region_name", "regionname")
		l.Section = get("section_name", "sectionname")
		l.Address = get("address", "location")
		l.Community = get("community_name", "community")
		l.Kind = get("kind_name", "kindname")
		l.Layout = get("layout_str", "room_str", "layout", "room_name", "room")
		l.Area = get("area_name", "area")
		l.Floor = get("floor_name")
		l.Building = get("shape_name")
		if digits.MatchString(l.Layout) && l.Layout != "0" {
			l.Layout += "房"
		}
		if digits.MatchString(l.Area) {
			l.Area += "坪"
		}
		l.Poster = get("role_name", "nick_name", "role")
		l.Updated = get("refresh_time")
		l.Views = get("yesterday_hit", "views")
		l.Transit = get("nearby")
		if pic := get("cover", "photo", "img"); strings.HasPrefix(pic, "https://") {
			l.Photos = []string{pic}
		}
		for _, key := range []string{"tags", "tag", "label"} {
			a, _ := m[key].([]any)
			for _, tag := range a {
				switch t := tag.(type) {
				case string:
					l.Tags = append(l.Tags, t)
				case map[string]any:
					for _, k := range []string{"value", "name", "text"} {
						if v, ok := t[k].(string); ok {
							l.Tags = append(l.Tags, v)
							break
						}
					}
				}
			}
		}
		out = append(out, l)
	}
	if len(out) == 0 && len(p.Data.Items) > 0 {
		return nil, 0, errors.New("清單缺少物件 ID")
	}
	return out, total, nil
}

var positionRE = regexp.MustCompile(`positionRound\s*:\s*\{[^{}]*?lat:\s*([-\w$.]+),\s*lng:\s*([-\w$.]+)`)
var paramsRE = regexp.MustCompile(`function\s*\(([^()]*)\)\s*\{`)

func position(js string) (float64, float64) {
	m := positionRE.FindStringSubmatch(js)
	if m == nil {
		return 0, 0
	}
	params := paramsRE.FindStringSubmatch(js)
	args := strings.LastIndex(js, "}(")
	if len(params) > 1 && args >= 0 {
		// Nuxt uses a positional argument list. Never evaluate page scripts.
		names := strings.Split(params[1], ",")
		values := arguments(js[args+2:])
		if len(names) == len(values) {
			for i, k := range names {
				for j := 1; j <= 2; j++ {
					if m[j] == strings.TrimSpace(k) {
						m[j] = strings.Trim(values[i], " \"")
					}
				}
			}
		}
	}
	lat, _ := strconv.ParseFloat(m[1], 64)
	lng, _ := strconv.ParseFloat(m[2], 64)
	if lat >= 1 && lat <= 90 && lng >= 1 && lng <= 180 {
		return lat, lng
	}
	return 0, 0
}

func arguments(s string) []string {
	var out []string
	start, depth := 0, 0
	quoted, escape := false, false
	for i, c := range s {
		if escape {
			escape = false
			continue
		}
		if quoted && c == '\\' {
			escape = true
			continue
		}
		if c == '"' {
			quoted = !quoted
			continue
		}
		if quoted {
			continue
		}
		switch c {
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			if depth == 0 {
				return append(out, s[start:i])
			}
			depth--
		case ',':
			if depth == 0 {
				out = append(out, s[start:i])
				start = i + 1
			}
		}
	}
	return nil
}

func (l *listing) parseDetail(r io.Reader) error {
	doc, e := goquery.NewDocumentFromReader(r)
	if e != nil {
		return e
	}
	if doc.Find(".info-board, .detail-section, .facility, .desc-item").Length() == 0 {
		return errors.New("詳情格式不符")
	}
	text := func(s *goquery.Selection) string { return strings.TrimSpace(s.First().Text()) }
	l.Info = map[string]string{}
	l.Title = first(text(doc.Find("h1")), l.Title)
	l.Address = first(text(doc.Find(".address .load-map")), l.Address)
	l.Poster = first(text(doc.Find(".contact .base-info-pc .name")), l.Poster)
	l.Company = text(doc.Find(".contact .company-info"))
	l.Description = text(doc.Find(".house-condition-content .article"))
	if l.Rent == 0 {
		l.Rent = amount(text(doc.Find(".house-price strong")))
	}
	if doc.Find(".house-label .label-item").Length() > 0 {
		l.Tags = nil
		l.CompleteTags = true
	}
	doc.Find(".house-label .label-item, .preferred-tag").Each(func(_ int, s *goquery.Selection) {
		if t := text(s); t != "" && !slices.Contains(l.Tags, t) {
			l.Tags = append(l.Tags, t)
		}
	})
	doc.Find(".pattern > span").Each(func(_ int, s *goquery.Selection) {
		t := text(s)
		switch {
		case strings.ContainsAny(t, "房廳衛"):
			l.Layout = t
		case strings.Contains(t, "坪"):
			l.Area = t
		case strings.ContainsAny(t, "F樓"):
			l.Floor = t
		case t != "":
			l.Building = t
		}
	})
	doc.Find(".detail-section .item, .service .desc-item").Each(func(_ int, s *goquery.Selection) {
		k := strings.TrimRight(text(s.Find(".label, .desc-label")), "：: ")
		if k != "" {
			l.Info[k] = text(s.Find(".value, .desc-value"))
		}
	})
	doc.Find(".facility dl").Each(func(_ int, s *goquery.Selection) {
		t := text(s.Find("dd"))
		if s.HasClass("del") {
			l.Missing = append(l.Missing, t)
		} else {
			l.Provided = append(l.Provided, t)
		}
	})
	var photos album
	doc.Find("script").Each(func(_ int, s *goquery.Selection) {
		js := s.Text()
		if strings.Contains(js, "positionRound") && l.Lat == 0 {
			l.Lat, l.Lng = position(js)
		}
		if s.AttrOr("type", "") == "application/ld+json" {
			photos.parse(js)
		}
	})
	photos.previews(doc)
	if len(photos.urls) > 0 {
		l.Photos = photos.urls
		l.hasAlbum = true
	}
	return nil
}

type facts struct {
	Evaluation *evaluation `json:"evaluation,omitempty"`
	Rooms      float64     `json:"rooms,omitempty"`
	Bathrooms  float64     `json:"bathrooms,omitempty"`
	Ping       float64     `json:"ping,omitempty"`
	Floor      float64     `json:"floor,omitempty"`
	Top        float64     `json:"top_floor,omitempty"`
	Lease      int         `json:"minimum_lease_months,omitempty"`
	Poster     string      `json:"poster,omitempty"`
	Building   string      `json:"building_type,omitempty"`
	Tags       []string    `json:"tags,omitempty"`
	Facilities []string    `json:"facilities,omitempty"`
	Missing    []string    `json:"missing_facilities,omitempty"`
}

var roomRE = regexp.MustCompile(`(\d+)房`)
var bathRE = regexp.MustCompile(`(\d+)衛`)
var areaRE = regexp.MustCompile(`^(\d+(?:\.\d+)?)`)
var floorRE = regexp.MustCompile(`^(\d+)[F樓]`)
var topRE = regexp.MustCompile(`/\s*(\d+)[F樓]`)
var leaseRE = regexp.MustCompile(`^(\d+)(年|個月|月)$`)

func num(re *regexp.Regexp, s string) float64 {
	m := re.FindStringSubmatch(s)
	if m == nil {
		return 0
	}
	n, _ := strconv.ParseFloat(m[1], 64)
	return n
}

func (l listing) facts() facts {
	f := facts{Rooms: num(roomRE, l.Layout), Bathrooms: num(bathRE, l.Layout), Ping: num(areaRE, l.Area), Floor: num(floorRE, l.Floor), Top: num(topRE, l.Floor), Building: first(l.Building, l.Info["型態"])}
	for _, v := range []string{"屋主", "代理人", "仲介"} {
		if strings.HasPrefix(l.Poster, v) {
			f.Poster = v
		}
	}
	t := l.Info["最短租期"]
	f.Lease = map[string]int{"一年": 12, "半年": 6, "兩年": 24, "二年": 24, "一個月": 1, "三個月": 3, "六個月": 6}[t]
	if m := leaseRE.FindStringSubmatch(t); m != nil {
		f.Lease, _ = strconv.Atoi(m[1])
		if m[2] == "年" {
			f.Lease *= 12
		}
	}
	f.Tags = l.Tags
	f.Facilities = equipment(l.Provided)
	f.Missing = equipment(l.Missing)
	return f
}
