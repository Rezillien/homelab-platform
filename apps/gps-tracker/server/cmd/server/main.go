// Command server runs the GPS tracker ingest and query service: an HTTP API
// for trackers to report their location, an MQTT subscriber as an
// alternative ingest path, and a WebSocket feed the game client can use for
// live updates.
package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"gps-tracker-server/internal/api"
	"gps-tracker-server/internal/fog"
	"gps-tracker-server/internal/game"
	"gps-tracker-server/internal/history"
	"gps-tracker-server/internal/locatoon"
	"gps-tracker-server/internal/mqtt"
	"gps-tracker-server/internal/thermo"
	"gps-tracker-server/internal/tracker"
)

func main() {
	addr := ":" + envOr("PORT", "8080")
	ingestToken := os.Getenv("INGEST_TOKEN")

	pinTTL, err := time.ParseDuration(envOr("PIN_TTL", "1h"))
	if err != nil {
		log.Fatalf("invalid PIN_TTL: %v", err)
	}

	histDBPath := envOr("HISTORY_DB_PATH", "./data/history.db")
	hist, err := history.Open(histDBPath)
	if err != nil {
		log.Fatalf("history: %v", err)
	}
	defer hist.Close()
	log.Printf("logging tracker history to %s", histDBPath)

	gameDBPath := envOr("GAME_DB_PATH", "./data/game.db")
	games, err := game.Open(gameDBPath)
	if err != nil {
		log.Fatalf("game: %v", err)
	}
	defer games.Close()

	signer := game.NewSigner(loadOrGenerateSecret("SESSION_SECRET",
		"existing sessions won't survive a restart"))
	adminPassword := loadOrGenerateSecret("ADMIN_PASSWORD",
		"nobody knows it, so /admin can't be used until you set ADMIN_PASSWORD")

	store := tracker.NewStore(pinTTL)
	hub := api.NewHub(games, signer)
	go hub.Run()
	go expireLoop(store, hub, hist, pinTTL)

	fogStore := fog.NewStore()
	thermoStore := thermo.NewStore()
	locatoonStore := locatoon.NewStore()
	srv := api.NewServer(store, hub, hist, fogStore, thermoStore, locatoonStore, games, signer)
	srv.AdminPassword = adminPassword

	router := api.NewRouter(srv, ingestToken)

	if brokerURL := os.Getenv("MQTT_BROKER_URL"); brokerURL != "" {
		cfg := mqtt.Config{
			BrokerURL: brokerURL,
			ClientID:  envOr("MQTT_CLIENT_ID", "gps-tracker-server"),
			Topic:     envOr("MQTT_TOPIC", "trackers/+/location"),
			ShotTopic: envOr("MQTT_SHOT_TOPIC", "trackers/+/shot"),
			Username:  os.Getenv("MQTT_USERNAME"),
			Password:  os.Getenv("MQTT_PASSWORD"),
		}
		client, err := mqtt.Subscribe(cfg, srv)
		if err != nil {
			log.Fatalf("mqtt: %v", err)
		}
		defer client.Disconnect(250)

		// Safe to set after NewRouter() above -- handlers read s.TriggerShot
		// at request time (via the *Server pointer router already holds),
		// not when the router was built, and this runs well before
		// ListenAndServe() starts accepting requests below.
		srv.TriggerShot = func(trackerID string) error {
			return mqtt.TriggerShot(client, trackerID)
		}
		srv.TriggerBuzz = func(trackerID string) error {
			return mqtt.TriggerBuzz(client, trackerID)
		}
	} else {
		log.Println("MQTT_BROKER_URL not set, skipping MQTT ingest")
	}

	httpSrv := &http.Server{
		Addr:    addr,
		Handler: router,
	}

	go func() {
		log.Printf("gps-tracker-server listening on %s (ingest auth: %v)", addr, ingestToken != "")
		if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("http server: %v", err)
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	<-stop

	log.Println("shutting down...")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := httpSrv.Shutdown(ctx); err != nil {
		log.Printf("shutdown error: %v", err)
	}
}

// loadOrGenerateSecret reads envVar, or generates a fresh random value if
// it's unset, so the server still starts with no config, at the cost
// described by consequence. The value is never logged: logs get shipped and
// kept, and a secret printed there is a leaked secret. Set envVar to choose
// the value (the chart does, from a sops Secret; `make start` writes a
// random one to .env).
func loadOrGenerateSecret(envVar, consequence string) string {
	if v := os.Getenv(envVar); v != "" {
		return v
	}
	v, err := game.RandomSecret()
	if err != nil {
		log.Fatalf("%s: generate: %v", envVar, err)
	}
	log.Printf("%s not set: generated a random one for this run and didn't log it (%s)", envVar, consequence)
	return v
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

// expireLoop periodically purges trackers that haven't reported within ttl,
// tells connected clients to drop their pins, and logs the offline
// transition. It never returns.
func expireLoop(store *tracker.Store, hub *api.Hub, hist *history.DB, ttl time.Duration) {
	if ttl <= 0 {
		return
	}
	interval := ttl / 10
	if interval < 5*time.Second {
		interval = 5 * time.Second
	}
	if interval > time.Minute {
		interval = time.Minute
	}

	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for range ticker.C {
		for _, id := range store.Expire() {
			log.Printf("tracker %s expired after %s of inactivity", id, ttl)
			hub.BroadcastRemoved(id)
			if err := hist.RecordStatus(id, history.EventOffline, time.Now()); err != nil {
				log.Printf("history: %v", err)
			}
		}
	}
}
