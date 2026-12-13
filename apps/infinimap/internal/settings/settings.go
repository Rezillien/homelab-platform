// Package settings holds Infinimap's game settings that can change while it
// runs: whether players may type (hints, region themes, nicknames), the GPU
// budget, the per-IP limits and the choice timeout. In the cluster they
// come from settings.json in the prompt ConfigMap (the chart's game.*
// values) and are re-read every few seconds, so a change needs no restart.
package settings

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sync/atomic"
	"time"
)

// Settings is one consistent set; read it with Get, never piecemeal.
type Settings struct {
	// UserInput allows hints and nicknames. Off for the public: then those
	// never reach the map or the model.
	UserInput bool `json:"userInput"`
	// RegionThemes lets the first visitor inside a cell type its theme. It
	// is separate from UserInput: themes are the heart of the game, so they
	// stay on in public unless switched off here.
	RegionThemes bool `json:"regionThemes"`
	// CellsPerHour caps model calls (clicks and pre-generation) per rolling
	// hour; 0 means no cap.
	CellsPerHour int `json:"cellsPerHour"`
	// ChoiceSeconds is how long a clicker has to pick an option before the
	// server picks one by weight.
	ChoiceSeconds int `json:"choiceSeconds"`
	// PerIP limits each client address (play/limits.go).
	PerIP PerIP `json:"perIP"`
}

// PerIP are the limits per client.
type PerIP struct {
	Pending         int `json:"pending"`         // clicks waiting or being chosen
	ClicksPerMinute int `json:"clicksPerMinute"` // 0: no limit
	Streams         int `json:"streams"`         // open event streams; 0: no limit
}

// Default is used until a settings file is read: the LAN behaviour.
var Default = Settings{
	UserInput:     true,
	RegionThemes:  true,
	CellsPerHour:  0,
	ChoiceSeconds: 30,
	PerIP:         PerIP{Pending: 2, ClicksPerMinute: 0, Streams: 0},
}

// File is the settings file's name in the settings directory.
const File = "settings.json"

var current atomic.Pointer[Settings]

func init() { Use(Default) }

// Use makes s the settings from now on.
func Use(s Settings) { current.Store(&s) }

// Get returns the settings in use.
func Get() Settings { return *current.Load() }

// Check reports values that would break the game.
func (s Settings) Check() error {
	switch {
	case s.CellsPerHour < 0:
		return errors.New("cellsPerHour must be 0 or more")
	case s.ChoiceSeconds < 5 || s.ChoiceSeconds > 600:
		return errors.New("choiceSeconds must be between 5 and 600")
	case s.PerIP.Pending < 1:
		return errors.New("perIP.pending must be at least 1")
	case s.PerIP.ClicksPerMinute < 0 || s.PerIP.Streams < 0:
		return errors.New("perIP limits must be 0 (no limit) or more")
	}
	return nil
}

// Load reads dir/settings.json over Default: fields the file leaves out keep
// their default. A missing file is Default.
func Load(dir string) (Settings, error) {
	s := Default
	b, err := os.ReadFile(filepath.Join(dir, File))
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&s); err != nil {
		return Default, fmt.Errorf("%s: %w", File, err)
	}
	return s, s.Check()
}

// Watch loads dir now and every interval until ctx ends. A broken file is
// logged and ignored: the last good settings stay.
func Watch(ctx context.Context, dir string, interval time.Duration, log *slog.Logger) {
	reload := func() {
		s, err := Load(dir)
		if err != nil {
			log.Warn("settings file not used", "dir", dir, "err", err)
			return
		}
		if s != Get() {
			Use(s)
			log.Info("settings loaded", "user_input", s.UserInput, "region_themes", s.RegionThemes, "cells_per_hour", s.CellsPerHour,
				"choice_s", s.ChoiceSeconds, "per_ip", s.PerIP)
		}
	}
	reload()
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			reload()
		}
	}
}
