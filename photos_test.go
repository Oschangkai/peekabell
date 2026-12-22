package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/Oschangkai/peekabell/internal/nest"
	"github.com/Oschangkai/peekabell/internal/search"
	"github.com/Oschangkai/peekabell/internal/store"
	"github.com/Oschangkai/peekabell/internal/telegram"
)

func TestDetailAlbum(t *testing.T) {
	const thumb = "https://img1." + nest.Domain + "/a.jpg!400x300.jpg"
	const large = "https://img1." + nest.Domain + "/a.jpg!1000x.water2.jpg"
	const other = "https://invalid.test/b.jpg"
	l := search.Listing{Photos: []string{thumb}}
	must(t, nest.ParseDetail(&l, strings.NewReader(fixture+`
 <script type="application/ld+json">{"image":["https://invalid.test/logo"]}</script>
 <script type="application/ld+json">[{"@graph":[{"image":["`+thumb+`",{"url":"`+other+`"},"`+other+`"]}]}]</script>
 <section class="album"><img data-src="`+large+`"></section>`)))
	if !slices.Equal(l.Photos, []string{large, other}) {
		t.Fatal(l.Photos)
	}
	l.DetailAt = 1
	fresh := search.Listing{Photos: []string{thumb}}
	nest.MergeListing(&fresh, l)
	if !slices.Equal(fresh.Photos, l.Photos) {
		t.Fatal("lost cached album", fresh.Photos)
	}
	for _, body := range []string{"", `<section class="album"><img src="` + thumb + `"></section>`} {
		partial := search.Listing{Photos: []string{thumb}}
		must(t, nest.ParseDetail(&partial, strings.NewReader(fixture+body)))
		partial.DetailAt = 2
		nest.MergeListing(&partial, l)
		if !slices.Equal(partial.Photos, l.Photos) {
			t.Fatal("partial detail lost cached album", partial.Photos)
		}
	}
	next := search.Listing{Photos: []string{thumb}}
	must(t, nest.ParseDetail(&next, strings.NewReader(fixture+`<script type="application/ld+json">{"image":{"contentUrl":"`+other+`"}}</script>`)))
	next.DetailAt = 2
	nest.MergeListing(&next, l)
	if !slices.Equal(next.Photos, []string{other}) {
		t.Fatal("stale photos", next.Photos)
	}
}

func TestPhotoGroups(t *testing.T) {
	for _, n := range []int{2, 10, 11, 21} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				a := setup(t)
				l := search.Listing{ID: "7", Title: "test", Seen: 1}
				l.Lat, l.Lng = 25, 121
				for i := range n {
					l.Photos = append(l.Photos, fmt.Sprintf("https://invalid.test/%d.jpg", i))
				}
				must(t, store.Save(a.db, l, ""))
				must(t, store.Finish(a.db, a.cfg.Load(), "r", map[string]search.Matches{"7": {"": {"A"}}}))
				var photos, methods []string
				a.bot = telegram.Bot{URL: "https://invalid.test/", HTTP: fake(func(r *http.Request) (int, string) {
					methods = append(methods, r.URL.Path)
					var p struct {
						Markup keyboardWrapper `json:"reply_markup"`
						Media  []struct{ Type, Media string }
					}
					must(t, json.NewDecoder(r.Body).Decode(&p))
					switch r.URL.Path {
					case "/sendMessage":
						if len(p.Markup.Keys) == 0 {
							t.Fatal("missing buttons")
						}
					case "/sendMediaGroup":
						if len(p.Media) < 2 || len(p.Media) > 10 {
							t.Fatal(len(p.Media))
						}
						for _, m := range p.Media {
							if m.Type != "photo" {
								t.Fatal(m)
							}
							photos = append(photos, m.Media)
						}
						if n == 2 {
							return 400, `{"ok":false}`
						}
						return 200, `{"ok":true,"result":[]}`
					case "/sendLocation":
					default:
						t.Fatal(r.URL.Path)
					}
					return 200, `{"ok":true,"result":{"message_id":87}}`
				})}
				must(t, a.deliver(t.Context(), "7"))
				if !slices.Equal(photos, l.Photos) || len(methods) != 2+(n+9)/10 || methods[0] != "/sendMessage" || methods[len(methods)-1] != "/sendLocation" {
					t.Fatal(methods, photos)
				}
				check(t, a, "SELECT message_id FROM notifications", 87)
				check(t, a, "SELECT sum(delivered) FROM daily_stats", 1)
			})
		})
	}
}

type keyboardWrapper struct {
	Keys telegram.Keyboard `json:"inline_keyboard"`
}
