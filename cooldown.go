package main

import (
	"fmt"
	"time"

	"github.com/Oschangkai/peekabell/internal/search"
)

func (n nest) pause(d time.Duration) error {
	_, err := n.db.Exec("UPDATE throttle SET next_at=max(next_at,?)", time.Now().Add(d).UnixMilli())
	return err
}

func (n nest) throttle() (int64, int64, error) {
	var request, round int64
	err := n.db.QueryRow("SELECT next_at,round_at FROM throttle").Scan(&request, &round)
	return request, round, err
}

type scrapeCooldown struct {
	until      int64
	canConfirm bool
}

func (n nest) cooldown(now time.Time) (scrapeCooldown, error) {
	request, round, err := n.throttle()
	if err != nil {
		return scrapeCooldown{}, err
	}
	until := max(request, round)
	if until <= now.UnixMilli() {
		return scrapeCooldown{}, nil
	}
	// get still enforces the per-request delay. A longer backoff blocks confirmation.
	return scrapeCooldown{until: until, canConfirm: round > now.UnixMilli() && request <= now.Add(search.MaxGapSeconds*time.Second).UnixMilli()}, nil
}

func (n nest) beginRound(zone *time.Location) error {
	limit, err := n.cooldown(time.Now())
	if err != nil {
		return err
	}
	if limit.until != 0 && !(n.confirmed && limit.canConfirm) {
		return fmt.Errorf("冷卻中，下次可爬取時間 %s", time.UnixMilli(limit.until).In(zone).Format(time.DateTime))
	}
	_, err = n.db.Exec("UPDATE throttle SET round_at=?", time.Now().Add(search.RoundGap).UnixMilli())
	return err
}
