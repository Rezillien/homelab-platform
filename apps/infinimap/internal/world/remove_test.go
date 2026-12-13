package world

import (
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"testing"
)

// Removing a cell takes everything inside it; clearing a theme
// frees it for the next visitor; both survive a snapshot.

func mp(t *testing.T, s string) Path {
	t.Helper()
	p, err := ParsePath(s)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func put(t *testing.T, w *World, path string, x, y int) {
	t.Helper()
	if err := w.Set(mp(t, path), Coord{x, y}, Cell{Name: path + "@" + string(rune('0'+x))}); err != nil {
		t.Fatalf("set %s %d:%d: %v", path, x, y, err)
	}
}

func TestRemoveTakesTheSubtree(t *testing.T) {
	w := New("Medieval", 100)
	put(t, w, "", 1, 1)
	put(t, w, "", 2, 2)
	put(t, w, "1,1", 0, 0)
	put(t, w, "1,1", 3, 3)
	put(t, w, "1,1/0,0", 5, 5)
	put(t, w, "2,2", 4, 4)
	if err := w.SetTheme(mp(t, "1,1"), "Swamp", "nick"); err != nil {
		t.Fatal(err)
	}
	rev := w.Rev()

	n, err := w.Remove(Path{}, Coord{1, 1})
	if err != nil || n != 4 {
		t.Fatalf("Remove = %d, %v; want 4 (the cell, two inside, one deeper)", n, err)
	}
	if w.Count() != 2 || w.Get(Path{}, Coord{1, 1}) != nil || w.Opened(mp(t, "1,1")) {
		t.Fatalf("after removal: count %d, cell %v, inside opened %v", w.Count(), w.Get(Path{}, Coord{1, 1}), w.Opened(mp(t, "1,1")))
	}
	if theme, _ := w.MapTheme(mp(t, "1,1")); theme != "" {
		t.Fatalf("the removed map kept its theme %q", theme)
	}
	if w.Get(mp(t, "2,2"), Coord{4, 4}) == nil {
		t.Fatal("a sibling's inner map was removed")
	}
	if w.Rev() == rev {
		t.Fatal("Remove didn't bump the revision (no snapshot would be written)")
	}
	// The cell can be generated again.
	put(t, w, "", 1, 1)
	if _, err := w.Remove(Path{}, Coord{9, 9}); !errors.Is(err, ErrNotInMap) {
		t.Fatalf("removing nothing: %v", err)
	}
	if _, err := w.Remove(mp(t, "2,2"), Coord{10, 0}); !errors.Is(err, ErrBadCoord) {
		t.Fatalf("outside the inner map: %v", err)
	}
}

func TestClearTheme(t *testing.T) {
	w := New("Medieval", 100)
	put(t, w, "", 1, 1)
	p := mp(t, "1,1")
	if err := w.SetTheme(p, "Swamp", "nick"); err != nil {
		t.Fatal(err)
	}
	if err := w.ClearTheme(p); err != nil {
		t.Fatal(err)
	}
	if theme, by := w.MapTheme(p); theme != "" || by != "" {
		t.Fatalf("theme %q by %q after clearing", theme, by)
	}
	if err := w.SetTheme(p, "Lake", "other"); err != nil {
		t.Fatalf("setting a theme again: %v", err)
	}
	if err := w.ClearTheme(Path{}); !errors.Is(err, ErrNoThemeOK) {
		t.Fatalf("the world's theme: %v", err)
	}
	if err := w.ClearTheme(mp(t, "5,5")); !errors.Is(err, ErrNoTheme) {
		t.Fatalf("a map without a theme: %v", err)
	}
}

func TestRemovalSurvivesASnapshot(t *testing.T) {
	file := filepath.Join(t.TempDir(), "world.json.gz")
	w := New("Medieval", 100)
	put(t, w, "", 1, 1)
	put(t, w, "1,1", 0, 0)
	put(t, w, "", 2, 2)
	if err := w.SetTheme(mp(t, "2,2"), "Swamp", "nick"); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Remove(Path{}, Coord{1, 1}); err != nil {
		t.Fatal(err)
	}
	if err := w.ClearTheme(mp(t, "2,2")); err != nil {
		t.Fatal(err)
	}
	if err := w.Save(file); err != nil {
		t.Fatal(err)
	}
	r, err := Open(file, "Medieval", 100, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	if r.Count() != 1 || r.Get(Path{}, Coord{1, 1}) != nil || r.MapCells(mp(t, "1,1")) != 0 {
		t.Fatalf("reloaded: count %d", r.Count())
	}
	if theme, _ := r.MapTheme(mp(t, "2,2")); theme != "" {
		t.Fatalf("reloaded theme %q", theme)
	}
}
