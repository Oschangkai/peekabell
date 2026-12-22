package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Oschangkai/peekabell/internal/search"
	"github.com/Oschangkai/peekabell/internal/store"
	"github.com/Oschangkai/peekabell/internal/telegram"
)

func enqueuePhotos(t *testing.T, a *app, id string, n int) search.Listing {
	t.Helper()
	l := search.Listing{ID: id, Title: "test", Seen: 1}
	for i := range n {
		l.Photos = append(l.Photos, fmt.Sprintf("https://invalid.test/%d.jpg", i))
	}
	must(t, store.Save(a.db, l, ""))
	must(t, store.Finish(a.db, a.cfg.Load(), "run", map[string]search.Matches{id: {"": {"filter"}}}))
	return l
}

func TestPhotoRetry(t *testing.T) {
	for _, n := range []int{1, 21} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				a := setup(t)
				l := enqueuePhotos(t, a, "7", n)
				var main, edit, groups int
				a.bot = telegram.Bot{URL: "https://invalid.test/", HTTP: fake(func(r *http.Request) (int, string) {
					var p struct {
						Chat  int64 `json:"chat_id"`
						ID    int64 `json:"message_id"`
						Reply struct {
							ID int64 `json:"message_id"`
						} `json:"reply_parameters"`
						Markup keyboardWrapper `json:"reply_markup"`
						Media  json.RawMessage
					}
					must(t, json.NewDecoder(r.Body).Decode(&p))
					if p.Chat != -22 {
						t.Fatal("wrong chat", p.Chat)
					}
					switch r.URL.Path {
					case "/sendPhoto":
						return 400, `{"ok":false}`
					case "/sendMessage":
						main++
					case "/editMessageMedia":
						edit++
						var media struct{ Media, Caption string }
						must(t, json.Unmarshal(p.Media, &media))
						if p.ID != 77 || media.Media != l.Photos[0] || media.Caption == "" || len(p.Markup.Keys) == 0 {
							t.Fatal("invalid edit", p, media)
						}
						if edit == 1 {
							return 503, `{"ok":false}`
						}
					case "/sendMediaGroup":
						groups++
						var media []struct{ Media string }
						must(t, json.Unmarshal(p.Media, &media))
						var got []string
						for _, m := range media {
							got = append(got, m.Media)
						}
						want := [][]string{l.Photos[:10], l.Photos[10:19], l.Photos[19:], l.Photos[10:19]}
						if p.Reply.ID != 77 || groups > 4 || !slices.Equal(got, want[groups-1]) {
							t.Fatal("wrong batch", groups, got)
						}
						if groups == 2 {
							return 503, `{"ok":false}`
						}
						if groups == 1 {
							return 200, `{"ok":true,"result":[{"message_id":78}]}`
						}
						return 200, `{"ok":true,"result":[{"message_id":88}]}`
					default:
						t.Fatal(r.URL.Path)
					}
					return 200, `{"ok":true,"result":{"message_id":77}}`
				})}
				must(t, a.drain(t.Context()))
				check(t, a, "SELECT count(*) FROM notification_parts", 1)
				must(t, store.Initialize(a.db))
				a.cfg.Load().Telegram.Chat = -33
				must(t, store.Save(a.db, search.Listing{ID: "7", Seen: 2, Photos: []string{"https://invalid.test/new"}}, ""))
				must(t, a.drain(t.Context()))
				check(t, a, "SELECT count(*) FROM notification_parts", 1)
				time.Sleep(time.Minute)
				must(t, a.drain(t.Context()))
				check(t, a, "SELECT count(*) FROM notification_parts", 0)
				check(t, a, "SELECT sum(delivered) FROM daily_stats", 1)
				if n == 21 {
					check(t, a, "SELECT message_id FROM album_links", 78)
				}
				if main != 1 || n == 1 && edit != 2 || n == 21 && groups != 4 {
					t.Fatal(main, edit, groups)
				}
			})
		})
	}
}

func TestNotificationBackoff(t *testing.T) {
	for i, n := range []int{1, 2, 4, 8, 16, 16, 16} {
		if retryDelay(i+1) != time.Duration(n)*time.Minute {
			t.Fatal(i)
		}
	}
	synctest.Test(t, func(t *testing.T) {
		a := setup(t)
		enqueuePhotos(t, a, "7", 2)
		enqueuePhotos(t, a, "8", 0)
		var main, groups int
		a.bot = telegram.Bot{URL: "https://invalid.test/", HTTP: fake(func(r *http.Request) (int, string) {
			switch r.URL.Path {
			case "/sendMessage":
				main++
			case "/sendMediaGroup":
				groups++
				if groups == 1 {
					return 429, `{"ok":false,"parameters":{"retry_after":1200}}`
				}
				return 200, `{"ok":true,"result":[{"message_id":8}]}`
			default:
				t.Fatal(r.URL.Path)
			}
			return 200, `{"ok":true,"result":{"message_id":7}}`
		})}
		must(t, a.drain(t.Context()))
		a.retryAfter = time.Time{}
		must(t, store.Initialize(a.db))
		time.Sleep(17 * time.Minute)
		must(t, a.drain(t.Context()))
		if main != 1 || groups != 1 {
			t.Fatal("rate limit bypassed", main, groups)
		}
		time.Sleep(3 * time.Minute)
		must(t, a.drain(t.Context()))
		if main != 2 || groups != 2 {
			t.Fatal("queue did not resume", main, groups)
		}
	})
}
