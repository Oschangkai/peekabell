package store

import (
	"database/sql"
	"time"
)

func PauseRequests(db *sql.DB, until time.Time) error {
	_, err := db.Exec("UPDATE throttle SET next_at=max(next_at,?)", until.UnixMilli())
	return err
}

func Throttle(db *sql.DB) (int64, int64, error) {
	var request, round int64
	err := db.QueryRow("SELECT next_at,round_at FROM throttle").Scan(&request, &round)
	return request, round, err
}

func SetNextRound(db *sql.DB, until time.Time) error {
	_, err := db.Exec("UPDATE throttle SET round_at=?", until.UnixMilli())
	return err
}
