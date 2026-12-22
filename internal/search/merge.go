package search

import (
	"maps"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

// Only these five dimensions have equivalent local checks. All other
// parameters (including location batches and strict options) must match.
type query struct {
	fixed              url.Values
	price, area, floor Bounds
	rooms, baths       []string
	branches           []Branch
}

func (q query) encode() string {
	params := maps.Clone(q.fixed)
	number := func(x *int) string {
		if x == nil {
			return ""
		}
		return strconv.Itoa(*x)
	}
	for k, v := range map[string]Bounds{"rentprice": q.price, "area": q.area, "floor": q.floor} {
		if v == (Bounds{}) {
			continue
		}
		sep := ","
		if k == "floor" {
			sep = "_"
		}
		params.Set(k, number(v.Min)+sep+number(v.Max))
	}
	if len(q.rooms) > 0 {
		params.Set("multiRoom", strings.Join(q.rooms, ","))
	}
	if len(q.baths) > 0 {
		params.Set("multiToilet", strings.Join(q.baths, ","))
	}
	return params.Encode()
}

func unionBounds(a, b Bounds) (Bounds, bool) {
	common := a
	common.intersect(b)
	if !common.valid() {
		return Bounds{}, false
	}
	if b.Min == nil || a.Min != nil && *b.Min < *a.Min {
		a.Min = b.Min
	}
	if b.Max == nil || a.Max != nil && *b.Max > *a.Max {
		a.Max = b.Max
	}
	return a, true
}

func unionOptions(a, b []string) []string {
	// An omitted constraint accepts every option.
	if len(a) == 0 || len(b) == 0 {
		return nil
	}
	ids := slices.Concat(a, b)
	slices.Sort(ids)
	return slices.Compact(ids)
}

func (q *query) merge(other query) bool {
	if !maps.EqualFunc(q.fixed, other.fixed, slices.Equal[[]string]) {
		return false
	}
	price, p := unionBounds(q.price, other.price)
	area, a := unionBounds(q.area, other.area)
	floor, f := unionBounds(q.floor, other.floor)
	if !p || !a || !f {
		return false
	}
	q.price, q.area, q.floor = price, area, floor
	q.rooms = unionOptions(q.rooms, other.rooms)
	q.baths = unionOptions(q.baths, other.baths)
	q.branches = append(q.branches, other.branches...)
	return true
}

// A wider range can bridge two previously separate groups. Repeat until stable.
func mergeQueries(queries []query) []query {
again:
	for i := range queries {
		for j := i + 1; j < len(queries); j++ {
			if queries[i].merge(queries[j]) {
				queries = slices.Delete(queries, j, j+1)
				goto again
			}
		}
	}
	return queries
}
