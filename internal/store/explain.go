package store

import (
	"database/sql"
	"encoding/json"

	"github.com/Oschangkai/peekabell/internal/search"
)

type Explanation struct {
	Found, Baseline   bool
	Title, Status     string
	Seen, Sent, Retry int64
	Evaluation        *search.Evaluation
}

func Explain(db *sql.DB, id string) (Explanation, error) {
	var r Explanation
	var raw string
	err := db.QueryRow(`SELECT l.id IS NOT NULL,coalesce(l.title,''),coalesce(l.last_seen_at,0),
 coalesce(f.attributes,'{}'),coalesce(n.status,''),coalesce(n.sent_at,0),
 coalesce(n.retry_at,0),b.listing_id IS NOT NULL
 FROM (SELECT ? AS id) x
 LEFT JOIN listings l ON l.id=x.id
 LEFT JOIN listing_facts f ON f.listing_id=x.id
 LEFT JOIN notifications n ON n.listing_id=x.id
 LEFT JOIN baseline_ids b ON b.listing_id=x.id`, id).Scan(&r.Found, &r.Title, &r.Seen, &raw, &r.Status, &r.Sent, &r.Retry, &r.Baseline)
	if err != nil {
		return r, err
	}
	var f search.Facts
	if err = json.Unmarshal([]byte(raw), &f); err != nil {
		return r, err
	}
	r.Evaluation = f.Evaluation
	return r, nil
}
