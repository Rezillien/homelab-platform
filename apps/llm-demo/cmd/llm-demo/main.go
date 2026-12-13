// Command llm-demo serves the structured-output demo: a page that sends
// ready-made or custom JSON Schema tasks to llama-server on the home GPU
// and shows the reply streaming in, whether it validates, and how fast it
// came.
//
// Configuration, all optional:
//
//	LISTEN      address to listen on      (default :8080)
//	LLM_URL     llama-server base URL     (default http://llama-server:8080)
//	PARALLEL    generations at once       (default 1, match llama-server --parallel)
//	MAX_TOKENS  per reply                 (default 1200)
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"llm-demo/internal/llm"
	"llm-demo/internal/server"
	"llm-demo/internal/web"
)

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	if err := run(log); err != nil {
		log.Error("exit", "err", err)
		os.Exit(1)
	}
}

func run(log *slog.Logger) error {
	addr := env("LISTEN", ":8080")
	client := &llm.Client{
		BaseURL: env("LLM_URL", "http://llama-server:8080"),
		// No overall timeout: a reply streams for up to server.GenerateLimit,
		// and the request context ends it.
		HTTP: &http.Client{Transport: &http.Transport{
			ResponseHeaderTimeout: 2 * time.Minute, // prompt processing, queueing in llama-server
			IdleConnTimeout:       90 * time.Second,
		}},
	}
	parallel, err := intEnv("PARALLEL", 1)
	if err != nil {
		return err
	}
	maxTokens, err := intEnv("MAX_TOKENS", 1200)
	if err != nil {
		return err
	}

	srv := &http.Server{
		Addr:              addr,
		Handler:           server.New(client, web.Static(), parallel, maxTokens, log).Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		IdleTimeout:       120 * time.Second,
		// No WriteTimeout: responses are streams bounded by GenerateLimit.
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	errc := make(chan error, 1)
	go func() {
		log.Info("listening", "addr", addr, "llm", client.BaseURL, "parallel", parallel, "max_tokens", maxTokens)
		errc <- srv.ListenAndServe()
	}()
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdown); err != nil && !errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	return nil
}

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func intEnv(k string, def int) (int, error) {
	v := os.Getenv(k)
	if v == "" {
		return def, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 {
		return 0, errors.New(k + " must be a positive integer")
	}
	return n, nil
}
