package nest

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/Oschangkai/peekabell/internal/search"
	"github.com/Oschangkai/peekabell/internal/store"
)

const Domain = "591.com.tw"

func requestGap() time.Duration {
	seconds := search.MinGapSeconds + rand.IntN(search.MaxGapSeconds-search.MinGapSeconds+1)
	return time.Duration(seconds) * time.Second
}

type Client struct {
	DB        *sql.DB
	HTTP      *http.Client
	Base, BFF string
	Run       string
	Warn      func(string, string, ...any)
	Confirmed bool
}

func wait(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}

var ErrStopped = errors.New("Nest 已暫停請求")

func (n Client) Get(ctx context.Context, target string, read func(io.Reader) error) error {
	for attempt := 0; attempt < 3; attempt++ {
		next, _, e := store.Throttle(n.DB)
		if e != nil {
			return errors.Join(ErrStopped, e)
		}
		if e := wait(ctx, time.Until(time.UnixMilli(next))); e != nil {
			return e
		}
		req, e := http.NewRequestWithContext(ctx, "GET", target, nil)
		if e != nil {
			return e
		}
		if req.URL.RawQuery != "" {
			q := req.URL.Query()
			q.Set("timestamp", fmt.Sprint(time.Now().UnixMilli()))
			req.URL.RawQuery = q.Encode()
		}
		req.Header.Set("device", "pc")
		req.Header.Set("Origin", n.Base)
		req.Header.Set("Referer", n.Base+"/")
		req.Header.Set("User-Agent", "Peekabell/1.0")
		if e = n.Pause(requestGap()); e != nil {
			return errors.Join(ErrStopped, e)
		}
		res, e := n.HTTP.Do(req)
		if e != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
		} else {
			code := res.StatusCode
			if code == 200 {
				err := read(io.LimitReader(res.Body, 8<<20))
				res.Body.Close()
				if err != nil {
					return errors.Join(ErrStopped, n.Pause(time.Hour), err)
				}
				return nil
			}
			res.Body.Close()
			if (code == 404 || code == 410) && res.Header.Get("Retry-After") == "" {
				return fmt.Errorf("HTTP %d", code)
			}
			if code < 500 || res.Header.Get("Retry-After") != "" {
				delay := time.Hour
				raw := res.Header.Get("Retry-After")
				if secs, e := strconv.Atoi(raw); e == nil {
					delay = max(delay, time.Duration(secs)*time.Second)
				} else if dt, e := http.ParseTime(raw); e == nil {
					delay = max(delay, time.Until(dt))
				}
				return errors.Join(ErrStopped, fmt.Errorf("HTTP %d", code), n.Pause(delay))
			}
		}
		if n.Warn != nil {
			n.Warn("request_failed", "Nest 暫時無法回應", "run", n.Run, "attempt", attempt+1)
		}
		if err := n.Pause(time.Minute << attempt); err != nil {
			return err
		}
	}
	return errors.Join(ErrStopped, n.Pause(time.Hour))
}

func ValidEndpoint(s string) bool {
	u, e := url.Parse(s)
	return e == nil && u.Scheme == "https" && u.Host != "" && u.User == nil && u.RawQuery == ""
}
