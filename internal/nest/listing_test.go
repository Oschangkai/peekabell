package nest

import (
	"strings"
	"testing"

	"github.com/Oschangkai/peekabell/internal/search"
)

func TestPage(t *testing.T) {
	items, total, err := Page(strings.NewReader(`{"data":{"total":"0","items":[],"recomData":[{"id":"10"}]}}`), "")
	if err != nil {
		t.Fatal(err)
	}
	if total != 0 || len(items) != 0 {
		t.Fatal(items)
	}
	_, _, err = Page(strings.NewReader(`{"data":{"total":"0"}}`), "")
	if err == nil {
		t.Fatal("missing items should stop scan")
	}
}

func TestDetailSection(t *testing.T) {
	var l search.Listing
	const html = `<div class="detail-section"><div class="item"><span class="label">最短租期</span><span class="value">一年</span></div></div>`
	if err := ParseDetail(&l, strings.NewReader(html)); err != nil {
		t.Fatal(err)
	}
	if l.Info["最短租期"] != "一年" {
		t.Fatal(l.Info)
	}
}
