// Command aag-dev runs the gate, router and reports over Postgres with one demo system (widgets
// and a "reset" action), for development and the API walk. Its tokens are fixed dev tokens: never
// expose it beyond the loopback interface.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ljammula/agent-approval-gate/core/auth"
)

func main() {
	if err := run(); err != nil {
		log.Fatalf("aag-dev: %v", err)
	}
}

func run() error {
	dbURL := flag.String("database-url", os.Getenv("AAG_DATABASE_URL"), "Postgres URL (AAG_DATABASE_URL)")
	tokenPath := flag.String("dev-tokens", os.Getenv("AAG_DEV_TOKENS"), "path of the dev tokens JSON (AAG_DEV_TOKENS)")
	addr := flag.String("addr", envOr("AAG_ADDR", "127.0.0.1:8090"), "listen address (AAG_ADDR)")
	allowNonLoopback := flag.Bool("allow-non-loopback", false, "listen on a non-loopback address (never with the committed dev tokens)")
	flag.Parse()
	if *dbURL == "" || *tokenPath == "" {
		return errors.New("AAG_DATABASE_URL and AAG_DEV_TOKENS are required")
	}
	if !isLoopbackAddr(*addr) {
		if !*allowNonLoopback {
			return fmt.Errorf("refusing to listen on %q: not a loopback address (use -allow-non-loopback to override)", *addr)
		}
		log.Printf("WARNING: listening on non-loopback address %q; the committed dev tokens must not be used", *addr)
	}
	tokens, err := loadTokens(*tokenPath)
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
	if err := migrate(ctx, pool); err != nil {
		return err
	}
	app, err := newApp(pool, tokens, systemClock{})
	if err != nil {
		return err
	}
	return serve(ctx, *addr, app)
}

// isLoopbackAddr says whether a host:port address names only the loopback interface: localhost or
// a loopback IP. An empty host (all interfaces) and any other name are not.
func isLoopbackAddr(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func loadTokens(path string) (*auth.DevTokens, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	return auth.ParseDevTokens(f)
}

// serve listens on addr, logs the address it got (the walk reads it), and stops on ctx.
func serve(ctx context.Context, addr string, h http.Handler) error {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	srv := &http.Server{Handler: h, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second, IdleTimeout: 60 * time.Second}
	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()
	log.Printf("aag-dev listening on %s", ln.Addr())
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return srv.Shutdown(shutdownCtx)
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
