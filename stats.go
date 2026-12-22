package main

import "github.com/Oschangkai/peekabell/internal/store"
import (
	"time"
)

type stats struct {
	last, day, total, all store.Counts
	manual                bool
	progress              string
}

func (a *app) getStats(zone *time.Location) (stats, error) {
	day, all, err := store.Totals(a.db, zone)
	if err != nil {
		return stats{}, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return stats{last: a.last, day: day, total: a.total, all: all, manual: a.manual, progress: a.progress}, nil
}
