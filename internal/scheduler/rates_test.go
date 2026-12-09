package scheduler

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/alexlm78/compte/internal/banguat"
	"github.com/alexlm78/compte/internal/db"
	"github.com/alexlm78/compte/internal/ecb"
	"github.com/alexlm78/compte/internal/store"
	"github.com/alexlm78/compte/migrations"
)

type fakeBanguat struct {
	rate  banguat.Rate
	err   error
	calls int
}

func (f *fakeBanguat) Today(context.Context) (banguat.Rate, error) { f.calls++; return f.rate, f.err }

type fakeECB struct {
	rates []ecb.Rate
	err   error
	calls int
}

func (f *fakeECB) Latest(context.Context) ([]ecb.Rate, error) { f.calls++; return f.rates, f.err }

func newStore(t *testing.T) *store.Store {
	t.Helper()
	d, err := db.Open(":memory:", migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	return store.New(d)
}

func TestRefreshRates(t *testing.T) {
	s := newStore(t)
	bg := &fakeBanguat{rate: banguat.Rate{From: "USD", To: "GTQ", Rate: "7.6529", Date: "2026-12-09"}}
	eb := &fakeECB{rates: []ecb.Rate{
		{From: "EUR", To: "USD", Rate: "1.0832", Date: "2026-12-09"},
		{From: "EUR", To: "JPY", Rate: "163.45", Date: "2026-12-09"}, // not an app currency
	}}
	day1 := time.Date(2026, 12, 9, 8, 0, 0, 0, time.UTC)

	// off by default: nothing is fetched
	RefreshRates(context.Background(), s, bg, eb, day1)
	if bg.calls+eb.calls != 0 {
		t.Fatalf("disabled sources were called: %d %d", bg.calls, eb.calls)
	}

	yes := true
	if _, err := s.SetSettings(store.SettingsInput{AutoRatesBanguat: &yes, AutoRatesECB: &yes}); err != nil {
		t.Fatal(err)
	}
	RefreshRates(context.Background(), s, bg, eb, day1)
	rates, _ := s.ListRates()
	if len(rates) != 2 || bg.calls != 1 || eb.calls != 1 {
		t.Fatalf("first run: %+v calls=%d/%d", rates, bg.calls, eb.calls)
	}

	// same day: not fetched again
	RefreshRates(context.Background(), s, bg, eb, day1.Add(5*time.Hour))
	if bg.calls != 1 || eb.calls != 1 {
		t.Fatalf("same day refetched: %d %d", bg.calls, eb.calls)
	}

	// next day, same published value and date (weekend): fetched, but no duplicate row
	RefreshRates(context.Background(), s, bg, eb, day1.Add(24*time.Hour))
	if rates, _ = s.ListRates(); len(rates) != 2 || bg.calls != 2 || eb.calls != 2 {
		t.Fatalf("next day: %d rates calls=%d/%d", len(rates), bg.calls, eb.calls)
	}

	// a new value is stored; a failing source is retried on the next check
	bg.rate = banguat.Rate{From: "USD", To: "GTQ", Rate: "7.7", Date: "2026-12-11"}
	eb.err = errors.New("down")
	day3 := day1.Add(48 * time.Hour)
	RefreshRates(context.Background(), s, bg, eb, day3)
	RefreshRates(context.Background(), s, bg, eb, day3.Add(time.Hour))
	if rates, _ = s.ListRates(); len(rates) != 3 || bg.calls != 3 || eb.calls != 4 {
		t.Fatalf("day 3: %d rates calls=%d/%d", len(rates), bg.calls, eb.calls)
	}
	eb.err = nil
	RefreshRates(context.Background(), s, bg, eb, day3.Add(2*time.Hour))
	if eb.calls != 5 {
		t.Fatalf("ecb should have recovered: %d", eb.calls)
	}
}
