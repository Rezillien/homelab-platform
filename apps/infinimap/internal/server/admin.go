package server

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"infinimap/internal/play"
	"infinimap/internal/world"
)

// Admin is the operator API: clear one inner map's theme, or
// remove one cell with everything inside it, without wiping the world.
//
//	GET    /admin/map?path=            {path, theme, themeBy, cells}
//	DELETE /admin/theme?path=          the inner map's theme (not the world's)
//	DELETE /admin/cell?path=&x=&y=     the cell and every map inside it
//
// It has no login: it listens on its own address (ADMIN_LISTEN, default
// 127.0.0.1:8081), loopback inside the pod and in no Service or Ingress.
// The way in is `kubectl port-forward`, which the cluster's RBAC gates.
type Admin struct {
	Game *play.Game
	Log  *slog.Logger
	// Save writes the snapshot now, so a removal survives a restart
	// before the next periodic save. Nil without a SNAPSHOT.
	Save func() error
}

// Handler returns the admin routes.
func (a *Admin) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /admin/map", a.getMap)
	mux.HandleFunc("DELETE /admin/theme", a.clearTheme)
	mux.HandleFunc("DELETE /admin/cell", a.removeCell)
	return mux
}

func (a *Admin) getMap(w http.ResponseWriter, r *http.Request) {
	p, err := world.ParsePath(r.URL.Query().Get("path"))
	if err != nil {
		adminError(w, http.StatusBadRequest, err)
		return
	}
	theme, by := a.Game.World.MapTheme(p)
	if p.Depth() == 0 {
		theme = a.Game.World.Theme
	}
	writeAdmin(w, map[string]any{"path": p.String(), "theme": theme, "themeBy": by, "cells": a.Game.World.MapCells(p)})
}

func (a *Admin) clearTheme(w http.ResponseWriter, r *http.Request) {
	p, err := world.ParsePath(r.URL.Query().Get("path"))
	if err != nil {
		adminError(w, http.StatusBadRequest, err)
		return
	}
	old, by := a.Game.World.MapTheme(p)
	switch err := a.Game.World.ClearTheme(p); {
	case errors.Is(err, world.ErrNoThemeOK):
		adminError(w, http.StatusBadRequest, err)
		return
	case err != nil:
		adminError(w, http.StatusNotFound, err)
		return
	}
	a.Log.Info("admin: theme cleared", "path", p.String(), "theme", old, "by", by)
	a.Game.Hub.Publish(p.String(), "theme", map[string]string{"theme": ""})
	writeAdmin(w, map[string]any{"path": p.String(), "cleared": old, "saved": a.save()})
}

func (a *Admin) removeCell(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	p, err := world.ParsePath(q.Get("path"))
	if err != nil {
		adminError(w, http.StatusBadRequest, err)
		return
	}
	x, err1 := strconv.Atoi(q.Get("x"))
	y, err2 := strconv.Atoi(q.Get("y"))
	if err1 != nil || err2 != nil {
		adminError(w, http.StatusBadRequest, errors.New("x and y must be integers"))
		return
	}
	c := world.Coord{X: x, Y: y}
	cell := a.Game.World.Get(p, c)
	removed, err := a.Game.World.Remove(p, c)
	switch {
	case errors.Is(err, world.ErrBadCoord):
		adminError(w, http.StatusBadRequest, err)
		return
	case err != nil:
		adminError(w, http.StatusNotFound, err)
		return
	}
	a.Log.Info("admin: cell removed", "path", p.String(), "x", x, "y", y, "name", cell.Name, "by", cell.By, "cells", removed)
	a.Game.Hub.Publish(p.String(), "removed", map[string]int{"x": x, "y": y})
	// Anyone looking at a map inside the removed cell: that map is gone.
	inside := p.Child(c).String()
	for _, watched := range a.Game.Hub.Paths() {
		if watched == inside || strings.HasPrefix(watched, inside+"/") {
			a.Game.Hub.Publish(watched, "reset", map[string]string{"path": watched})
		}
	}
	writeAdmin(w, map[string]any{"path": p.String(), "x": x, "y": y, "name": cell.Name, "removed": removed, "saved": a.save()})
}

// save reports whether the snapshot was written now; false without one
// (the periodic save still runs).
func (a *Admin) save() bool {
	if a.Save == nil {
		return false
	}
	if err := a.Save(); err != nil {
		a.Log.Error("admin: saving the snapshot", "err", err)
		return false
	}
	return true
}

func writeAdmin(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func adminError(w http.ResponseWriter, status int, err error) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
}
