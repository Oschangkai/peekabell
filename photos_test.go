package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
)

func TestDetailAlbum(t *testing.T) {
	const thumb = "https://img1." + nestDomain + "/a.jpg!400x300.jpg"
	const large = "https://img1." + nestDomain + "/a.jpg!1000x.water2.jpg"
	const other = "https://invalid.test/b.jpg"
	l := listing{Photos: []string{thumb}}
	must(t, l.parseDetail(strings.NewReader(fixture+`
 <script type="application/ld+json">{"image":["https://invalid.test/logo"]}</script>
 <script type="application/ld+json">[{"@graph":[{"image":["`+thumb+`",{"url":"`+other+`"},"`+other+`"]}]}]</script>
 <section class="album"><img data-src="`+large+`"></section>`)))
	if !slices.Equal(l.Photos, []string{large, other}) {
		t.Fatal(l.Photos)
	}
	l.DetailAt = 1
	fresh := listing{Photos: []string{thumb}}
	fresh.merge(l)
	if !slices.Equal(fresh.Photos, l.Photos) {
		t.Fatal("lost cached album", fresh.Photos)
	}
	for _, body := range []string{"", `<section class="album"><img src="` + thumb + `"></section>`} {
		partial := listing{Photos: []string{thumb}}
		must(t, partial.parseDetail(strings.NewReader(fixture+body)))
		partial.DetailAt = 2
		partial.merge(l)
		if !slices.Equal(partial.Photos, l.Photos) {
			t.Fatal("partial detail lost cached album", partial.Photos)
		}
	}
	next := listing{Photos: []string{thumb}}
	must(t, next.parseDetail(strings.NewReader(fixture+`<script type="application/ld+json">{"image":{"contentUrl":"`+other+`"}}</script>`)))
	next.DetailAt = 2
	next.merge(l)
	if !slices.Equal(next.Photos, []string{other}) {
		t.Fatal("stale photos", next.Photos)
	}
}

func TestPhotoGroups(t *testing.T) {
	for _, n := range []int{2, 10, 11, 21} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				a := setup(t)
				l := listing{ID: "7", Title: "test", Seen: 1}
				l.Lat, l.Lng = 25, 121
				for i := range n {
					l.Photos = append(l.Photos, fmt.Sprintf("https://invalid.test/%d.jpg", i))
				}
				must(t, save(a.db, l, ""))
				must(t, finish(a.db, a.cfg.Load(), "r", map[string]searchMatches{"7": {"": {"A"}}}))
				var photos, methods []string
				a.bot = bot{"https://invalid.test/", fake(func(r *http.Request) (int, string) {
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
	Keys keyboard `json:"inline_keyboard"`
}
