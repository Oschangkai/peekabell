package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
)

type fields map[string]any
type bot struct {
	url    string
	client *http.Client
}

type apiError struct{ Code, Retry int }

func (e apiError) Error() string { return fmt.Sprintf("Telegram HTTP %d", e.Code) }
func (b bot) call(ctx context.Context, method string, p fields, out any) error {
	body, e := json.Marshal(p)
	if e != nil {
		return e
	}
	req, e := http.NewRequestWithContext(ctx, "POST", b.url+method, bytes.NewReader(body))
	if e != nil {
		return errors.New("Telegram URL 無效")
	}
	req.Header.Set("Content-Type", "application/json")
	res, e := b.client.Do(req)
	if e != nil {
		return errors.New("Telegram 連線失敗")
	}
	defer res.Body.Close()
	var env struct {
		OK         bool
		Result     json.RawMessage
		Parameters struct {
			Retry int `json:"retry_after"`
		}
	}
	if e = json.NewDecoder(res.Body).Decode(&env); e != nil || !env.OK {
		return apiError{res.StatusCode, env.Parameters.Retry}
	}
	if out != nil {
		return json.Unmarshal(env.Result, out)
	}
	return nil
}

func button(label, data string) fields { return fields{"text": label, "callback_data": data} }

type keyboard [][]fields

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

// Full and compact cards end with the listing link. Keep it accessible
// even when the description exceeds the photo caption limit.
func clipMessage(text string, limit int) string {
	if i := strings.LastIndex(text, "\n\nhttps://"); i >= 0 {
		tail := text[i:]
		if n := limit - len([]rune(tail)); n > 0 {
			return clip(text[:i], n) + tail
		}
	}
	return clip(text, limit)
}

func (b bot) message(ctx context.Context, chat, id int64, photo, text string, k keyboard, entities ...fields) (int64, error) {
	method := "sendMessage"
	p := fields{"chat_id": chat, "reply_markup": fields{"inline_keyboard": k}}
	if k == nil {
		delete(p, "reply_markup")
	}
	if id != 0 {
		method = "editMessageText"
		p["message_id"] = id
	}
	if photo != "" {
		p["caption"] = clipMessage(text, 970)
		if len(entities) > 0 {
			p["caption_entities"] = entities
		}
		if id == 0 {
			method = "sendPhoto"
			p["photo"] = photo
		} else {
			method = "editMessageCaption"
		}
	} else {
		p["text"] = clipMessage(text, 3900)
		if len(entities) > 0 {
			p["entities"] = entities
		}
		p["link_preview_options"] = fields{"is_disabled": true}
	}
	var res struct {
		ID int64 `json:"message_id"`
	}
	err := b.call(ctx, method, p, &res)
	if err == nil && res.ID == 0 {
		return 0, errors.New("缺少 message_id")
	}
	return res.ID, err
}

func (b bot) sendPhotos(ctx context.Context, chat, mid int64, photos []string) error {
	reply := fields{"message_id": mid, "allow_sending_without_reply": true}
	if len(photos) == 1 {
		return b.call(ctx, "sendPhoto", fields{"chat_id": chat, "photo": photos[0], "reply_parameters": reply}, nil)
	}
	for len(photos) > 0 {
		size := albumSize(len(photos))
		media := make([]fields, 0, size)
		for _, photo := range photos[:size] {
			media = append(media, fields{"type": "photo", "media": photo})
		}
		if err := b.call(ctx, "sendMediaGroup", fields{"chat_id": chat, "media": media, "reply_parameters": reply}, nil); err != nil {
			return err
		}
		photos = photos[size:]
		if len(photos) > 0 {
			if err := wait(ctx, time.Second); err != nil {
				return err
			}
		}
	}
	return nil
}

func albumSize(n int) int {
	if n == 11 {
		return 9
	} // Leave two photos for the last group.
	return min(10, n)
}

func (b bot) editCover(ctx context.Context, chat, id int64, cover, text string, k keyboard) error {
	return b.call(ctx, "editMessageMedia", fields{
		"chat_id": chat, "message_id": id,
		"media":        fields{"type": "photo", "media": cover, "caption": clipMessage(text, 970)},
		"reply_markup": fields{"inline_keyboard": k},
	}, nil)
}

// A rejected single photo can fall back to a text card. Keep its URL queued
// until editMessageMedia succeeds on that same card.
func (b bot) postCard(ctx context.Context, chat int64, photos []string, text string, k keyboard) (int64, []string, error) {
	if len(photos) == 1 {
		mid, err := b.message(ctx, chat, 0, photos[0], text, k)
		if api, ok := err.(apiError); !ok || api.Code != 400 || api.Retry > 0 {
			return mid, nil, err
		}
	}
	mid, err := b.message(ctx, chat, 0, "", text, k)
	return mid, photos, err
}
func wait(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}
