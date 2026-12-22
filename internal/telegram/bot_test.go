package telegram

import "testing"

func TestAlbumSize(t *testing.T) {
	for n := 2; n <= 100; n++ {
		for left := n; left > 0; {
			size := AlbumSize(left)
			if size < 2 || size > 10 || size > left {
				t.Fatalf("%d photos, %d remaining, batch %d", n, left, size)
			}
			left -= size
		}
	}
}
func TestInlineCodeUTF16(t *testing.T) {
	text, entities := InlineCode("🔔 ", "42", " 標題")
	if text != "🔔 42 標題" || len(entities) != 1 || entities[0]["offset"] != 3 || entities[0]["length"] != 2 {
		t.Fatal(text, entities)
	}
}
