package search

import (
	"strings"
	"testing"
)

func TestMergeSearch(t *testing.T) {
	raw := `database: test.db
timezone: Asia/Taipei
search:
  - name: 合租
    region: 新北市
    filters: [A, B, C]
filters:
  A: {price: {min: 13000, max: 32000}, rooms: {min: 1, max: 2}}
  B: {price: {min: 18000, max: 38000}, rooms: {min: 2, max: 3}}
  C: {price: {min: 20000, max: 43000}, rooms: {min: 3, max: 4}}
`
	base, err := Parse([]byte(raw))
	must(t, err)
	if len(base.Plans) != 3 {
		t.Fatal(base.Plans)
	}
	merged, err := Parse([]byte(strings.Replace(raw, "region:", "merge_search: true\n    region:", 1)))
	must(t, err)
	const key = "multiRoom=1%2C2%2C3%2C4&regionid=3&rentprice=13000%2C43000"
	branches := merged.Plans[key]
	if len(merged.Plans) != 1 || len(branches) != 3 || !strings.Contains(Plan(merged), "合併：3 組方案") {
		t.Fatal(Plan(merged))
	}
	for _, tc := range []struct {
		rent         int
		layout, want string
	}{
		{14000, "1房", "A"}, {21000, "3房", "BC"}, {41000, "1房", ""}, {41000, "5房", ""}, {41000, "", "C"},
	} {
		matches, _ := Evaluate(Listing{Rent: tc.rent, Summary: Summary{Layout: tc.layout}}, branches, "list")
		if got := strings.Join(matches["合租"], ""); got != tc.want {
			t.Fatalf("%+v got %q", tc, got)
		}
	}
}

func TestMergeBoundaries(t *testing.T) {
	const template = `database: test.db
timezone: Asia/Taipei
search:
  - region: 新北市
    merge_search: true
    strict_search: true
    filters: [A, B]
filters:
`
	for _, rules := range []string{
		"  A: {price: {max: 10}}\n  B: {price: {min: 11}}",
		"  A: {floor: {max: 2}}\n  B: {floor: {min: 3}}",
		"  A: {ping: {min: 20}}\n  B: {ping: {max: 19}}",
		"  A: {keywords: a}\n  B: {keywords: b}",
		"  A: {location: {sections: [板橋區]}}\n  B: {location: {sections: [新店區]}}",
		"  A: {facilities: {required: [冰箱]}}\n  B: {facilities: {required: [冷氣]}}",
	} {
		c, err := Parse([]byte(template + rules))
		must(t, err)
		if len(c.Plans) != 2 {
			t.Fatal(Plan(c))
		}
	}
	c, err := Parse([]byte(template + "  A: {price: {max: 20}, bathrooms: {max: 1}}\n  B: {price: {min: 20}, bathrooms: {min: 4}}"))
	must(t, err)
	if len(c.Plans["multiToilet=1%2C4_&regionid=3"]) != 2 {
		t.Fatal(Plan(c))
	}
}

func TestMergeSearchIsolation(t *testing.T) {
	c, err := Parse([]byte(`database: test.db
timezone: Asia/Taipei
search:
  - {name: 甲, region: 新北市, merge_search: true, filters: [A]}
  - {name: 乙, region: 新北市, merge_search: true, filters: [B]}
filters:
  A: {price: {max: 32000}}
  B: {price: {min: 20000}}
`))
	must(t, err)
	if len(c.Plans) != 2 {
		t.Fatal(Plan(c))
	}
}
