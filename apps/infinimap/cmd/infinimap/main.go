// Command infinimap serves Infinimap: an endless shared map that
// players fill cell by cell, with the GPU model deciding what is there.
//
// Configuration, all optional:
//
//	LISTEN            address to listen on          (default :8080)
//	LLM_URL           llama-server base URL         (default http://llama-server:8080)
//	WORLD_THEME       the world's theme             (default Medieval)
//	MAX_CELLS         cells before the world is full (default 200000)
//	QUEUE_MAX         queued clicks in total        (default 30)
//	MAX_WATCHERS      open event streams            (default 500)
//	TRUSTED_HOPS      proxies that add to X-Forwarded-For in front of the
//	                  app; the per-IP limits use the address they report
//	                  (default 0: the connection's address)
//	PREFETCH          pre-generate while idle       (default on; "off" disables)
//	SNAPSHOT          file the world is saved to every minute and on
//	                  shutdown, and loaded from on start (default: none,
//	                  the world lives only in memory)
//	PROMPT_DIR        system.txt, scale.txt, settings.json (user input,
//	                  limits, budget, choice time) and blocked.txt (more
//	                  blocked words), re-read every 10 s
//	                  (default: the built-in prompt and settings.Default)
//	ADMIN_LISTEN      the operator API's address: remove a theme or a cell.
// No login, so keep it on loopback and reach
//	                  it with kubectl port-forward    (default 127.0.0.1:8081;
//	                  "off" disables it)
package main

import (
	"context"
	"errors"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"infinimap/internal/gen"
	"infinimap/internal/moderate"
	"infinimap/internal/play"
	"infinimap/internal/server"
	"infinimap/internal/settings"
	"infinimap/internal/web"
	"infinimap/internal/world"
)

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	if err := run(log); err != nil {
		log.Error("exit", "err", err)
		os.Exit(1)
	}
}

func run(log *slog.Logger) error {
	var errs []error
	num := func(k string, def int) int {
		v := os.Getenv(k)
		if v == "" {
			return def
		}
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			errs = append(errs, errors.New(k+" must be a positive integer"))
		}
		return n
	}
	maxCells := num("MAX_CELLS", 200_000)
	queueMax := num("QUEUE_MAX", 30)
	watchers := num("MAX_WATCHERS", 500)
	hops := 0
	if os.Getenv("TRUSTED_HOPS") != "" {
		hops = num("TRUSTED_HOPS", 0)
	}
	if err := errors.Join(errs...); err != nil {
		return err
	}
	theme := env("WORLD_THEME", "Medieval")
	snap := os.Getenv("SNAPSHOT")
	w := world.New(theme, maxCells)
	if snap != "" {
		var err error
		if w, err = world.Open(snap, theme, maxCells, log); err != nil {
			return err
		}
	}

	g := &play.Game{
		World: w,
		Queue: play.NewQueue(queueMax),
		Hub:   play.NewHub(watchers),
		Model: &gen.Client{
			BaseURL: env("LLM_URL", "http://llama-server:8080"),
			HTTP:    &http.Client{Timeout: 2 * time.Minute},
		},
		Log:      log,
		Timeout:  90 * time.Second,
		Prefetch: os.Getenv("PREFETCH") != "off",
		Rand:     rand.New(rand.NewPCG(uint64(time.Now().UnixNano()), 0x1f2e3d)),
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if dir := os.Getenv("PROMPT_DIR"); dir != "" {
		go gen.Watch(ctx, dir, 10*time.Second, log)
		go settings.Watch(ctx, dir, 10*time.Second, log)
		go moderate.Watch(ctx, dir, 10*time.Second, log)
	}
	go g.Run(ctx)
	saved := make(chan struct{})
	if snap != "" {
		go func() {
			w.SaveEvery(ctx, snap, time.Minute, log)
			close(saved)
		}()
	} else {
		close(saved)
	}

	addr := env("LISTEN", ":8080")
	srv := &http.Server{
		Addr:              addr,
		Handler:           (&server.Server{Game: g, Static: web.Static(), Log: log, TrustedHops: hops}).Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		IdleTimeout:       120 * time.Second,
		// No WriteTimeout: /api/events streams for as long as the page is open.
	}
	errc := make(chan error, 2)
	go func() {
		log.Info("listening", "addr", addr, "theme", theme, "max_cells", maxCells,
			"queue_max", queueMax, "trusted_hops", hops)
		errc <- srv.ListenAndServe()
	}()
	var adminSrv *http.Server
	if adminAddr := env("ADMIN_LISTEN", "127.0.0.1:8081"); adminAddr != "off" {
		admin := &server.Admin{Game: g, Log: log}
		if snap != "" {
			admin.Save = func() error { return w.Save(snap) }
		}
		adminSrv = &http.Server{Addr: adminAddr, Handler: admin.Handler(), ReadHeaderTimeout: 10 * time.Second}
		go func() {
			log.Info("admin API listening", "addr", adminAddr)
			errc <- adminSrv.ListenAndServe()
		}()
	}
	select {
	case err := <-errc:
		stop()
		<-saved
		return err
	case <-ctx.Done():
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	srv.Shutdown(shutdown) // open event streams end when the deadline hits
	if adminSrv != nil {
		adminSrv.Shutdown(shutdown)
	}
	<-saved // the last snapshot
	return nil
}

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}
