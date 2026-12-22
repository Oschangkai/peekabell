package store

import (
	"database/sql"
	"fmt"
	"time"
)

type Counts struct{ Scraped, Filtered, Delivered int }

func (c Counts) String() string {
	return fmt.Sprintf("爬取 %d，過濾 %d，送達 %d", c.Scraped, c.Filtered, c.Delivered)
}

func AddStats(db interface {
	Exec(string, ...any) (sql.Result, error)
}, day string, c Counts) error {
	_, err := db.Exec(`INSERT INTO daily_stats VALUES(?,?,?,?) ON CONFLICT(local_date) DO UPDATE SET
 scraped=scraped+excluded.scraped,filtered=filtered+excluded.filtered,delivered=delivered+excluded.delivered`, day, c.Scraped, c.Filtered, c.Delivered)
	return err
}

func Totals(db *sql.DB, zone *time.Location) (Counts, Counts, error) {
	var day, all Counts
	err := db.QueryRow(`SELECT
 coalesce(sum(scraped) FILTER(WHERE local_date=?1),0),
 coalesce(sum(filtered) FILTER(WHERE local_date=?1),0),
 coalesce(sum(delivered) FILTER(WHERE local_date=?1),0),
 coalesce(sum(scraped),0),coalesce(sum(filtered),0),coalesce(sum(delivered),0)
 FROM daily_stats`, time.Now().In(zone).Format(time.DateOnly)).Scan(&day.Scraped, &day.Filtered, &day.Delivered, &all.Scraped, &all.Filtered, &all.Delivered)

	return day, all, err
}
