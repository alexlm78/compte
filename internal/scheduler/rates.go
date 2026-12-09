package scheduler

import (
	"context"
	"log/slog"
	"time"

	"github.com/alexlm78/compte/internal/banguat"
	"github.com/alexlm78/compte/internal/ecb"
	"github.com/alexlm78/compte/internal/store"
)

// BanguatSource and ECBSource are the official rate providers (fakeable in tests).
type BanguatSource interface {
	Today(ctx context.Context) (banguat.Rate, error)
}

type ECBSource interface {
	Latest(ctx context.Context) ([]ecb.Rate, error)
}

// RunRates refreshes the official exchange rates once a day for the sources the user
// enabled under Propiedades. It checks right away and then every interval; a source that
// fails is retried on the next check, one that succeeded waits for the next day.
func RunRates(ctx context.Context, s *store.Store, bg BanguatSource, eb ECBSource, interval time.Duration) {
	RefreshRates(ctx, s, bg, eb, time.Now())
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-t.C:
			RefreshRates(ctx, s, bg, eb, now)
		}
	}
}

// RefreshRates runs the sources that are due on now's day. Failures are logged, never fatal.
func RefreshRates(ctx context.Context, s *store.Store, bg BanguatSource, eb ECBSource, now time.Time) {
	day := now.Format(store.DateLayout)
	due, err := s.AutoRatesDue(day)
	if err != nil {
		slog.Error("auto rates: read settings", "err", err)
		return
	}
	for _, src := range due {
		var n int
		switch {
		case src == "banguat" && bg != nil:
			n, err = refreshBanguat(ctx, s, bg)
		case src == "ecb" && eb != nil:
			n, err = refreshECB(ctx, s, eb)
		default:
			continue
		}
		if err != nil {
			slog.Warn("auto rates failed, will retry", "source", src, "err", err)
			continue
		}
		if err := s.MarkAutoRates(src, day); err != nil {
			slog.Error("auto rates: mark done", "source", src, "err", err)
			continue
		}
		slog.Info("auto rates updated", "source", src, "new", n)
	}
}

func refreshBanguat(ctx context.Context, s *store.Store, bg BanguatSource) (int, error) {
	r, err := bg.Today(ctx)
	if err != nil {
		return 0, err
	}
	_, saved, err := s.SaveRateIfNew(store.RateInput{From: r.From, To: r.To, Rate: r.Rate, Source: "banguat", Date: r.Date})
	if saved {
		return 1, err
	}
	return 0, err
}

// refreshECB saves EUR→X for the currencies the app has (EUR itself must be one of them).
func refreshECB(ctx context.Context, s *store.Store, eb ECBSource) (int, error) {
	currencies, err := s.ListCurrencies()
	if err != nil {
		return 0, err
	}
	have := map[string]bool{}
	for _, c := range currencies {
		have[c.Code] = true
	}
	if !have["EUR"] {
		return 0, nil // nothing to do without the euro; not a failure
	}
	all, err := eb.Latest(ctx)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, r := range all {
		if r.To == "EUR" || !have[r.To] {
			continue
		}
		_, saved, err := s.SaveRateIfNew(store.RateInput{From: r.From, To: r.To, Rate: r.Rate, Source: "ecb", Date: r.Date})
		if err != nil {
			return n, err
		}
		if saved {
			n++
		}
	}
	return n, nil
}
