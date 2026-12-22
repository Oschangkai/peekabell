package main

import (
	"database/sql"
	"fmt"
	"time"
)

type counts struct{ Scraped, Filtered, Delivered int }

func (c counts) String() string {
	return fmt.Sprintf("爬取 %d，過濾 %d，送達 %d", c.Scraped, c.Filtered, c.Delivered)
}

func addStats(db interface {
	Exec(string, ...any) (sql.Result, error)
}, day string, c counts) error {
	_, err := db.Exec(`INSERT INTO daily_stats VALUES(?,?,?,?) ON CONFLICT(local_date) DO UPDATE SET
 scraped=scraped+excluded.scraped,filtered=filtered+excluded.filtered,delivered=delivered+excluded.delivered`, day, c.Scraped, c.Filtered, c.Delivered)
	return err
}

type stats struct {
	last, day, total, all counts
	manual                bool
	progress              string
}

func (a *app) getStats(zone *time.Location) (stats, error) {
	var day, all counts
	err := a.db.QueryRow(`SELECT
 coalesce(sum(scraped) FILTER(WHERE local_date=?1),0),
 coalesce(sum(filtered) FILTER(WHERE local_date=?1),0),
 coalesce(sum(delivered) FILTER(WHERE local_date=?1),0),
 coalesce(sum(scraped),0),coalesce(sum(filtered),0),coalesce(sum(delivered),0)
 FROM daily_stats`, time.Now().In(zone).Format(time.DateOnly)).Scan(&day.Scraped, &day.Filtered, &day.Delivered, &all.Scraped, &all.Filtered, &all.Delivered)

	if err != nil {
		return stats{}, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return stats{last: a.last, day: day, total: a.total, all: all, manual: a.manual, progress: a.progress}, nil
}
