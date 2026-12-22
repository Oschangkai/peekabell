package nest

import (
	"strings"
	"testing"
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
