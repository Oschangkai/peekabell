package main

import (
	"context"
	"io"
	"log/slog"
	"os"
	"strings"
)

// Identify work by its owner, even when several modules share a Go file.
type logModule string

const (
	appLog      logModule = "app"
	configLog   logModule = "config"
	dbLog       logModule = "database"
	scheduleLog logModule = "schedule"
	scrapeLog   logModule = "scrape"
	telegramLog logModule = "telegram"
	notifyLog   logModule = "notify"
)

var logs = newLogger(os.Stderr)

func newLogger(w io.Writer) *slog.Logger {
	return slog.New(slog.NewTextHandler(w, &slog.HandlerOptions{
		// Emit the human-readable message after the searchable fields.
		ReplaceAttr: func(_ []string, a slog.Attr) slog.Attr {
			switch strings.ToLower(a.Key) {
			case "token", "bot_token", "telegram_bot_token", "authorization", "password", "secret", "api_key", "address":
				return slog.Attr{}
			}
			if a.Key == slog.MessageKey && a.Value.String() == "" {
				return slog.Attr{}
			}
			return a
		},
	}))
}

func (m logModule) write(level slog.Level, event, message string, fields ...any) {
	attrs := []any{"module", string(m), "event", event, "msg", strings.ReplaceAll(message, "\n", " · ")}
	logs.Log(context.Background(), level, "", append(attrs, fields...)...)
}

func (m logModule) info(event, message string, fields ...any) {
	m.write(slog.LevelInfo, event, message, fields...)
}

func (m logModule) warn(event, message string, fields ...any) {
	m.write(slog.LevelWarn, event, message, fields...)
}

func (m logModule) failure(event, message string, fields ...any) {
	m.write(slog.LevelError, event, message, fields...)
}
