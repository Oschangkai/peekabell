package nest

import (
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/PuerkitoBio/goquery"

	"github.com/Oschangkai/peekabell/internal/search"
)

func amount(s string) int {
	v, _ := strconv.Atoi(strings.TrimSpace(strings.TrimSuffix(strings.ReplaceAll(s, ",", ""), "元/月")))
	return max(0, v)
}

func Page(r io.Reader, base string) ([]search.Listing, int, error) {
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
	var out []search.Listing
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
		if !search.IsDigits(id) || len(id) > 32 {
			continue
		}
		l := search.Listing{ID: id, Title: get("title", "name"), URL: base + "/" + id, Rent: amount(get("price", "rent"))}
		l.Region = get("region_name", "regionname")
		l.Section = get("section_name", "sectionname")
		l.Address = get("address", "location")
		l.Community = get("community_name", "community")
		l.Kind = get("kind_name", "kindname")
		l.Layout = get("layout_str", "room_str", "layout", "room_name", "room")
		l.Area = get("area_name", "area")
		l.Floor = get("floor_name")
		l.Building = get("shape_name")
		if search.IsDigits(l.Layout) && l.Layout != "0" {
			l.Layout += "房"
		}
		if search.IsDigits(l.Area) {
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

func ParseDetail(l *search.Listing, r io.Reader) error {
	doc, e := goquery.NewDocumentFromReader(r)
	if e != nil {
		return e
	}
	if doc.Find(".info-board, .detail-section, .facility, .desc-item").Length() == 0 {
		return errors.New("詳情格式不符")
	}
	text := func(s *goquery.Selection) string { return strings.TrimSpace(s.First().Text()) }
	l.Info = map[string]string{}
	l.Title = search.First(text(doc.Find("h1")), l.Title)
	l.Address = search.First(text(doc.Find(".address .load-map")), l.Address)
	l.Poster = search.First(text(doc.Find(".contact .base-info-pc .name")), l.Poster)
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
		l.HasAlbum = true
	}
	return nil
}
func MergeListing(l *search.Listing, old search.Listing) {
	l.Title = search.First(l.Title, old.Title)
	l.Region = search.First(l.Region, old.Region)
	l.Section = search.First(l.Section, old.Section)
	l.Layout = search.First(l.Layout, old.Layout)
	l.Kind = search.First(l.Kind, old.Kind)
	l.Area = search.First(l.Area, old.Area)
	l.Floor = search.First(l.Floor, old.Floor)
	l.Community = search.First(l.Community, old.Community)
	l.Updated = search.First(l.Updated, old.Updated)
	l.Views = search.First(l.Views, old.Views)
	l.Transit = search.First(l.Transit, old.Transit)
	l.Poster = search.First(l.Poster, old.Poster)
	l.Address = search.First(l.Address, old.Address)
	l.Building = search.First(l.Building, old.Building)
	if len(l.Tags) == 0 || (l.DetailAt == 0 && old.CompleteTags) {
		l.Tags = old.Tags
	}
	if l.DetailAt == 0 {
		l.Detail = old.Detail
		l.DetailAt = old.DetailAt
	}
	mergePhotos(l, old)
}
