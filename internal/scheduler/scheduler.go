// Package scheduler runs periodic background work (reminder generation).
package scheduler

import (
	"context"
	"log/slog"
	"time"

	"github.com/alexlm78/compte/internal/store"
)

// Run generates reminders immediately and then every interval until ctx ends.
func Run(ctx context.Context, s *store.Store, interval time.Duration) {
	tick := func() {
		n, err := s.GenerateReminders(time.Now())
		if err != nil {
			slog.Error("generate reminders", "err", err)
			return
		}
		if err := s.PurgeExpiredSessions(time.Now()); err != nil {
			slog.Error("purge sessions", "err", err)
		}
		if n > 0 {
			slog.Info("reminders created", "count", n)
		}
	}
	tick()
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			tick()
		}
	}
}
