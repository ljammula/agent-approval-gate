package app

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/ljammula/agent-approval-gate/core/auth"
	"github.com/ljammula/agent-approval-gate/core/gate"
)

// outcomeSweepEvery is how often the outcome sweep runs.
const outcomeSweepEvery = 30 * time.Second

type wallClock struct{}

func (wallClock) Now() time.Time { return time.Now() }

func mainRun(name string, build func(gate.Clock) (Module, error)) error {
	dbURL := flag.String("database-url", os.Getenv("AAG_DATABASE_URL"), "Postgres URL (AAG_DATABASE_URL)")
	tokenPath := flag.String("dev-tokens", os.Getenv("AAG_DEV_TOKENS"), "path of the dev tokens JSON (AAG_DEV_TOKENS)")
	addr := flag.String("addr", envOr("AAG_ADDR", "127.0.0.1:8090"), "listen address (AAG_ADDR)")
	allowNonLoopback := flag.Bool("allow-non-loopback", false, "listen on a non-loopback address")
	flag.Parse()
	if *dbURL == "" || *tokenPath == "" {
		return errors.New("AAG_DATABASE_URL and AAG_DEV_TOKENS are required")
	}
	if !LoopbackAddr(*addr) {
		if !*allowNonLoopback {
			return fmt.Errorf("refusing to listen on %q: not a loopback address (use -allow-non-loopback to override)", *addr)
		}
		log.Printf("WARNING: listening on non-loopback address %q", *addr)
	}
	f, err := os.Open(*tokenPath)
	if err != nil {
		return err
	}
	tokens, err := auth.ParseDevTokens(f)
	_ = f.Close()
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	pool, err := pgxpool.New(ctx, *dbURL)
	if err != nil {
		return fmt.Errorf("connect: %w", err)
	}
	defer pool.Close()
	if err := Migrate(ctx, pool); err != nil {
		return err
	}
	module, err := build(wallClock{})
	if err != nil {
		return err
	}
	built, err := Build(pool, tokens, wallClock{}, module, tokens)
	if err != nil {
		return err
	}
	log.Printf("%s starting", name)
	// The sweep stops with ctx, before the deferred pool.Close; wait for it so no query meets a closed pool.
	swept := make(chan struct{})
	go func() { defer close(swept); built.Outcomes.Run(ctx, outcomeSweepEvery) }()
	defer func() { stop(); <-swept }()
	return Serve(ctx, *addr, built.Handler)
}

func envOr(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}
