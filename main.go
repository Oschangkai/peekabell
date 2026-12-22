package main

//go:generate go run gen_catalog.go catalog_data.go

import (
	"context"
	"database/sql"
	"os"
	"os/signal"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/Oschangkai/peekabell/internal/nest"
	"github.com/Oschangkai/peekabell/internal/search"
	"github.com/Oschangkai/peekabell/internal/store"
	"github.com/Oschangkai/peekabell/internal/telegram"
)

type app struct {
	db     *sql.DB
	bot    telegram.Bot
	source nest.Client

	cfg         atomic.Pointer[search.Config]
	admins      map[int64]bool
	start       time.Time
	retryAfter  time.Time
	mu          sync.Mutex
	total, last store.Counts
	run         string
	waiting     map[int64]int64 // admin ID -> chat awaiting a schedule
	progress    string
	manual      bool
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := execute(ctx, os.Args[1:]); err != nil {
		appLog.failure("failed", "執行失敗", "error", err)
		os.Exit(1)
	}
}
