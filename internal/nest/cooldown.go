package nest

import (
	"fmt"
	"time"

	"github.com/Oschangkai/peekabell/internal/search"
)

func (n Client) Pause(d time.Duration) error {
	_, err := n.DB.Exec("UPDATE throttle SET next_at=max(next_at,?)", time.Now().Add(d).UnixMilli())
	return err
}

func (n Client) throttle() (int64, int64, error) {
	var request, round int64
	err := n.DB.QueryRow("SELECT next_at,round_at FROM throttle").Scan(&request, &round)
	return request, round, err
}

type Cooldown struct {
	Until      int64
	CanConfirm bool
}

func (n Client) Cooldown(now time.Time) (Cooldown, error) {
	request, round, err := n.throttle()
	if err != nil {
		return Cooldown{}, err
	}
	until := max(request, round)
	if until <= now.UnixMilli() {
		return Cooldown{}, nil
	}
	// Get still enforces the per-request delay. A longer backoff blocks confirmation.
	return Cooldown{Until: until, CanConfirm: round > now.UnixMilli() && request <= now.Add(search.MaxGapSeconds*time.Second).UnixMilli()}, nil
}

func (n Client) BeginRound(zone *time.Location) error {
	limit, err := n.Cooldown(time.Now())
	if err != nil {
		return err
	}
	if limit.Until != 0 && !(n.Confirmed && limit.CanConfirm) {
		return fmt.Errorf("冷卻中，下次可爬取時間 %s", time.UnixMilli(limit.Until).In(zone).Format(time.DateTime))
	}
	_, err = n.DB.Exec("UPDATE throttle SET round_at=?", time.Now().Add(search.RoundGap).UnixMilli())
	return err
}
