package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// Preflight replaces the current game, so it must refuse anything
// but a local stack.
func TestRequireLoopback(t *testing.T) {
	for server, ok := range map[string]bool{
		"http://localhost:8081":        true,
		"http://127.0.0.1:8081":        true,
		"http://[::1]:8081":            true,
		"https://game.example.com":      false,
		"https://gps.home.example.com":  false,
		"http://10.20.10.20:8081":    false,
		"http://localhost.example.com": false,
		"not a url":                    false,
	} {
		if err := requireLoopback(server); (err == nil) != ok {
			t.Errorf("requireLoopback(%q) = %v, want ok=%v", server, err, ok)
		}
	}
}

// The loopback check covers the whole request: a redirect, even to another
// loopback port, is returned, not followed.
func TestClientDoesNotFollowRedirects(t *testing.T) {
	var reached atomic.Bool
	elsewhere := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reached.Store(true)
	}))
	defer elsewhere.Close()
	local := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, elsewhere.URL+r.URL.Path, http.StatusTemporaryRedirect)
	}))
	defer local.Close()

	resp, err := newClient(5*time.Second).Post(local.URL+"/api/v1/admin/games", "application/json",
		strings.NewReader(`{"name":"preflight"}`))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusTemporaryRedirect {
		t.Fatalf("status %d, want the 307 itself", resp.StatusCode)
	}
	if reached.Load() {
		t.Fatal("the POST followed the redirect")
	}
}
