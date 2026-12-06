// Command heph runs the Heph local quality platform.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/ssajaia/hephaestus/internal/config"
	"github.com/ssajaia/hephaestus/internal/database"
	"github.com/ssajaia/hephaestus/internal/dockerscan"
	"github.com/ssajaia/hephaestus/internal/languages"
	"github.com/ssajaia/hephaestus/internal/projects"
	"github.com/ssajaia/hephaestus/internal/runner"
	"github.com/ssajaia/hephaestus/internal/server"
	"github.com/ssajaia/hephaestus/internal/stress"
)

func main() {
	if err := run(); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			os.Exit(0)
		}
		fmt.Fprintln(os.Stderr, "heph: error:", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load(os.Args[1:], os.Getenv)
	if err != nil {
		return err
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))

	if !cfg.IsLoopback() {
		log.Warn("binding to a non-loopback address; Heph has no authentication and anyone who can reach this address can register paths on this machine", "host", cfg.Host)
	}

	db, err := database.Open(cfg.DBPath)
	if err != nil {
		return err
	}
	defer db.Close()
	log.Info("database ready", "path", cfg.DBPath)

	analyzer := languages.NewAnalyzer(db, log)
	defer analyzer.Close() // runs before db.Close: stops scans first
	if err := analyzer.Resume(context.Background()); err != nil {
		return err
	}

	load := stress.NewManager(db, log)
	defer load.Close() // runs before db.Close: saves a running test as stopped

	scans := dockerscan.NewManager(db, log)
	defer scans.Close() // runs before db.Close: stops a running scan first

	srv, err := server.New(projects.NewService(db), analyzer, runner.NewService(db, 0), load, scans, log, cfg.IsLoopback())
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return server.Run(ctx, cfg.Addr(), srv, log)
}
