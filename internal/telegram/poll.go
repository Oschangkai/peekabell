package telegram

import (
	"context"
	"time"
)

type User struct {
	ID    int64
	First string `json:"first_name"`
}

type Message struct {
	ID   int64 `json:"message_id"`
	From User
	Chat struct {
		ID    int64
		Title string
	}
	Text  string
	Photo []any
}

type Update struct {
	ID       int64 `json:"update_id"`
	Message  Message
	Callback struct {
		ID, Data string
		From     User
		Message  Message
	} `json:"callback_query"`
}

func (b Bot) Poll(ctx context.Context, ch chan<- Update, onError func(error)) {
	var offset int64
	for ctx.Err() == nil {
		var updates []Update
		err := b.Call(ctx, "getUpdates", Fields{"offset": offset, "timeout": 25, "allowed_updates": []string{"message", "callback_query"}}, &updates)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			onError(err)
			pause := 10 * time.Second
			if api, ok := err.(APIError); ok {
				pause = max(pause, time.Duration(api.Retry)*time.Second)
			}
			Wait(ctx, pause)
			continue
		}
		for _, u := range updates {
			select {
			case ch <- u:
				offset = u.ID + 1
			case <-ctx.Done():
				return
			}
		}
	}
}
