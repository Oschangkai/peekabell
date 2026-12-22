package search

import (
	"net/url"
	"strings"
	"testing"
)

func TestStrictSearch(t *testing.T) {
	raw := `database: test.db
timezone: Asia/Taipei
search:
  - region: 新北市
    strict_search: true
    facilities: {required: [冰箱, 衣櫃], excluded: [網路, 電視]}
    features: {required: [非社會住宅]}
    filters: [A, B, C]
filters:
  A: {facilities: {required: [冷氣, 有冰箱]}}
  B: {facilities: {required: [有冷氣]}}
  C:
    rent_includes: [水費, 管理費]
    building_type: {include: [電梯大樓]}
    notice: [男女皆可]
    fitment: [新裝潢]
`
	c, err := Parse([]byte(raw))
	must(t, err)
	if len(c.Plans) != 2 {
		t.Fatal(c.Plans)
	}
	for query, branches := range c.Plans {
		q, err := url.ParseQuery(query)
		must(t, err)
		if q.Get("other") != "non-social-housing" {
			t.Fatal(q)
		}
		switch q.Get("option") {
		case "cold,icebox":
			if len(branches) != 2 || len(q) != 3 {
				t.Fatal(query)
			}
		case "icebox":
			if q.Get("priceadd") != "1,4" || q.Get("shape") != "2" || q.Get("multiNotice") != "all_sex" || q.Get("fitment") != "99" {
				t.Fatal(q)
			}
		default:
			t.Fatal(q)
		}
		l := Listing{}
		l.Missing = []string{"衣櫃"}
		if ok, _ := Match(l, branches); ok {
			t.Fatal("local filtering skipped")
		}
	}
	for _, mode := range []string{"", "strict_search: false"} {
		cfg, err := Parse([]byte(strings.Replace(raw, "strict_search: true", mode, 1)))
		must(t, err)
		if len(cfg.Plans) != 1 || len(cfg.Plans["regionid=3"]) != 3 {
			t.Fatal(cfg.Plans)
		}
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
