package main

//go:generate go run gen_catalog.go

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
)

type app struct {
	db     *sql.DB
	bot    bot
	source nest.Client

	cfg         atomic.Pointer[search.Config]
	admins      map[int64]bool
	start       time.Time
	retryAfter  time.Time
	mu          sync.Mutex
	total, last counts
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
