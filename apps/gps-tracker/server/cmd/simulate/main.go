// Command simulate fakes one or more IoT GPS trackers by posting a slow
// random walk of positions to the ingest API. Useful for developing the game
// client before real hardware is wired up.
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"math/rand"
	"net/http"
	"strings"
	"time"
)

type reading struct {
	Lat float64 `json:"lat"`
	Lon float64 `json:"lon"`
}

func main() {
	server := flag.String("server", "http://localhost:8080", "gps-tracker-server base URL")
	ids := flag.String("ids", "tracker-1,tracker-2", "comma-separated tracker IDs to simulate")
	lat := flag.Float64("lat", 52.2297, "starting latitude")
	lon := flag.Float64("lon", 21.0122, "starting longitude")
	interval := flag.Duration("interval", 3*time.Second, "how often each tracker reports")
	token := flag.String("token", "", "bearer token, if the server requires INGEST_TOKEN")
	flag.Parse()

	trackerIDs := strings.Split(*ids, ",")
	seed := time.Now().UnixNano()

	for i, id := range trackerIDs {
		go run(id, *server, *token, *lat, *lon, *interval, seed+int64(i))
	}

	select {}
}

func run(id, server, token string, lat, lon float64, interval time.Duration, seed int64) {
	rng := rand.New(rand.NewSource(seed))
	client := &http.Client{Timeout: 5 * time.Second}
	url := fmt.Sprintf("%s/api/v1/trackers/%s/location", server, id)

	for {
		// Small random walk, roughly a few meters per tick.
		lat += (rng.Float64() - 0.5) * 0.0005
		lon += (rng.Float64() - 0.5) * 0.0005

		body, _ := json.Marshal(reading{Lat: lat, Lon: lon})
		req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(body))
		if err != nil {
			log.Printf("[%s] build request: %v", id, err)
			time.Sleep(interval)
			continue
		}
		req.Header.Set("Content-Type", "application/json")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}

		resp, err := client.Do(req)
		if err != nil {
			log.Printf("[%s] post: %v", id, err)
			time.Sleep(interval)
			continue
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusAccepted {
			log.Printf("[%s] unexpected status: %s", id, resp.Status)
		} else {
			log.Printf("[%s] lat=%.6f lon=%.6f", id, lat, lon)
		}

		time.Sleep(interval)
	}
}
