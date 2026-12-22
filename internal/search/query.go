package search

import (
	"errors"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

func (c *Config) QueryOrder() []string { return slices.Sorted(maps.Keys(c.Plans)) }

// Only send positive options known to the catalog. Keep every rule for local checks.
func (b Branch) strictOptions(visit func(param, name, code string)) {
	add := func(field, param string, names []string) {
		for _, name := range names {
			if field == "option" {
				name = "有" + strings.TrimPrefix(name, "有")
			}
			if code, ok := OptionCode(field, "", name); ok && code != "" {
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

func (b Branch) addStrictOptions(q url.Values) {
	values := map[string][]string{}
	b.strictOptions(func(param, _, code string) { values[param] = append(values[param], code) })
	for key, codes := range values {
		slices.Sort(codes)
		q.Set(key, strings.Join(slices.Compact(codes), ","))
	}
}

func (b Branch) queries(strict bool) ([]query, error) {
	q := url.Values{}
	var price, ping, floor, rooms, baths Bounds
	var loc location
	for _, r := range b.Rules {
		for _, v := range r.Exclude {
			code, _ := OptionCode("exclude", "", v)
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
				v, _ = OptionCode(k, "", v)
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
			if rooms != (Bounds{}) || baths != (Bounds{}) {
				return nil, errors.New("套房或雅房不能指定 rooms、bathrooms")
			}
		case "8":
			if rooms != (Bounds{}) || baths != (Bounds{}) || floor != (Bounds{}) || len(r.Notice)+len(r.Fitment)+len(r.Features.Required)+len(r.Building.Include)+len(r.Exclude)+len(r.Facilities.Required) > 0 {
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
	options := func(v Bounds, bathroom bool) []string {
		if v == (Bounds{}) {
			return nil
		}
		var ids []string
		for i := 1; i <= 4; i++ {
			if !v.allows(float64(i)) && !(i == 4 && v.Min != nil && *v.Min > 4) {
				continue
			}
			id := strconv.Itoa(i)
			if bathroom && i == 4 {
				id = "4_"
			}
			ids = append(ids, id)
		}
		return ids
	}
	request := query{price: price, area: ping, floor: floor, rooms: options(rooms, false), baths: options(baths, true), branches: []Branch{b}}
	if strict {
		b.addStrictOptions(q)
	}
	region := q.Get("regionid")
	lookup := func(key, parent string, names ...string) ([]string, error) {
		var ids []string
		for _, name := range names {
			codes, ok := OptionCode(key, parent, name)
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
		var result []query
		for part := range slices.Chunk(ids, size) {
			q.Set(key, strings.Join(part, ","))
			request.fixed = maps.Clone(q)
			result = append(result, request)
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
	request.fixed = q
	return []query{request}, nil
}

func (c *Config) compileQueries() error {
	order := 0
	for i, s := range c.Search {
		name := strings.TrimSpace(s.Name)
		if strings.ContainsAny(name, "\r\n") || s.Name != "" && name == "" {
			return fmt.Errorf("search[%d].name 請填入單行搜尋名稱", i)
		}
		if err := s.Condition.validate(); err != nil {
			return fmt.Errorf("search[%d]: %w", i, err)
		}
		var queries []query
		for j := 0; j < max(1, len(s.Filters.Any)); j++ {
			b := Branch{SearchIndex: i, Search: name, Names: slices.Clone(s.Filters.All), Rules: []Condition{s.Condition}}
			if len(s.Filters.Any) > 0 {
				b.Names = append(b.Names, s.Filters.Any[j])
			}
			for _, name := range b.Names {
				r, ok := c.Filters[name]
				if !ok {
					return fmt.Errorf("search[%d].filters 找不到 %q", i, name)
				}
				b.Rules = append(b.Rules, r)
			}
			b.order = order
			order++
			b.compilePreferences(c)
			qs, e := b.queries(s.StrictSearch)
			if e != nil {
				return fmt.Errorf("search[%d] %v: %w", i, b.Names, e)
			}
			queries = append(queries, qs...)
		}
		if s.MergeSearch {
			queries = mergeQueries(queries)
		}
		for _, q := range queries {
			key := q.encode()
			c.Plans[key] = append(c.Plans[key], q.branches...)
		}
	}
	return nil
}
