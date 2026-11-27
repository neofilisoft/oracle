// Command oracle runs Oracle as a standalone HTTP service.
//
//	ORACLE_MODEL=llama3.1 ORACLE_BASE_URL=http://localhost:11434/v1 oracle
//
// See the package documentation for every ORACLE_* variable.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/neofilisoft/oracle"
)

func main() {
	addr := flag.String("addr", envOr("ORACLE_ADDR", ":8787"), "listen address")
	showVersion := flag.Bool("version", false, "print version and exit")
	flag.Parse()
	if *showVersion {
		fmt.Println("oracle", oracle.Version)
		return
	}

	log := slog.New(slog.NewTextHandler(os.Stdout, nil))
	o, cfg, err := oracle.FromEnv()
	if err != nil {
		if errors.Is(err, oracle.ErrNotConfigured) {
			fmt.Fprintln(os.Stderr, "ORACLE_MODEL is required. Example for a local Ollama:")
			fmt.Fprintln(os.Stderr, "  ORACLE_BASE_URL=http://localhost:11434/v1 ORACLE_MODEL=llama3.1 oracle")
		} else {
			fmt.Fprintln(os.Stderr, err)
		}
		os.Exit(2)
	}

	srv := &http.Server{
		Addr:              *addr,
		Handler:           oracle.NewHandler(o, cfg),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    1 << 16,
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		log.Info("oracle listening", "addr", *addr, "version", oracle.Version, "model", o.ProviderName())
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Error("server failed", "err", err)
			stop()
		}
	}()
	<-ctx.Done()
	shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutdown)
}

func envOr(k, d string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return d
}
