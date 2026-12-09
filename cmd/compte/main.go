package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/alexlm78/compte/internal/banguat"
	"github.com/alexlm78/compte/internal/config"
	"github.com/alexlm78/compte/internal/db"
	"github.com/alexlm78/compte/internal/ecb"
	"github.com/alexlm78/compte/internal/scheduler"
	"github.com/alexlm78/compte/internal/server"
	"github.com/alexlm78/compte/internal/store"
	"github.com/alexlm78/compte/migrations"
)

func main() {
	if err := run(); err != nil {
		slog.Error("fatal", "err", err)
		os.Exit(1)
	}
}

func run() error {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "reset-password":
			return resetPassword(os.Args[2:])
		default:
			return fmt.Errorf("comando desconocido %q (disponible: reset-password)", os.Args[1])
		}
	}
	cfg := config.Load()

	database, err := db.Open(cfg.DBPath, migrations.FS)
	if err != nil {
		return err
	}
	defer database.Close()
	st := store.New(database)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	go scheduler.Run(ctx, st, time.Hour)
	// Daily official rates, only for the sources enabled under Propiedades.
	go scheduler.RunRates(ctx, st, banguat.New(cfg.BanguatURL), ecb.New(cfg.ECBURL), time.Hour)

	srv := &http.Server{Addr: cfg.Addr, Handler: server.New(st, server.Options{SecureCookie: cfg.SecureCookie, Rates: banguat.New(cfg.BanguatURL), ECB: ecb.New(cfg.ECBURL)}), ReadHeaderTimeout: 5 * time.Second}
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		srv.Shutdown(shutdown)
	}()

	slog.Info("compte listening", "addr", cfg.Addr, "db", cfg.DBPath)
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
