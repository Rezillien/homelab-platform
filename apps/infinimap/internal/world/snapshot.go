package world

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"time"
)

// Snapshots: the world is saved to one gzipped JSON file (on a PVC in the
// cluster) every minute when it changed, and on shutdown; it is loaded on
// start. A write goes to a temporary file in the same directory, is synced,
// then renamed over the old one, so a crash mid-write leaves the previous
// snapshot whole.

// snapshotVersion changes when the file format does.
const snapshotVersion = 1

type snapshot struct {
	Version int       `json:"version"`
	SavedAt time.Time `json:"saved_at"`
	Theme   string    `json:"world_theme"` // when saved; informational
	Maps    []snapMap `json:"maps"`
}

type snapMap struct {
	Path    string     `json:"path"`
	Theme   string     `json:"theme,omitempty"`
	ThemeBy string     `json:"theme_by,omitempty"`
	Cells   []snapCell `json:"cells"`
}

type snapCell struct {
	X    int  `json:"x"`
	Y    int  `json:"y"`
	Cell Cell `json:"cell"`
}

// Rev counts changes to the world; Save skips writing when it hasn't moved.
func (w *World) Rev() uint64 {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.rev
}

// afterCapture runs in Save between reading the world and writing the file
// (tests only).
var afterCapture = func() {}

// Save writes the world to file atomically. Saves are serialized from
// reading the world to the rename, so the last one to finish holds the
// newest state: the periodic saver can't undo an admin removal on disk.
func (w *World) Save(file string) error {
	w.saveMu.Lock()
	defer w.saveMu.Unlock()
	w.mu.RLock()
	s := snapshot{Version: snapshotVersion, SavedAt: time.Now().UTC(), Theme: w.Theme}
	for path, m := range w.maps {
		sm := snapMap{Path: path, Theme: m.theme, ThemeBy: m.themeBy, Cells: make([]snapCell, 0, len(m.cells))}
		for c, cell := range m.cells {
			cp := *cell
			cp.Alts = append([]Option(nil), cell.Alts...)
			sm.Cells = append(sm.Cells, snapCell{X: c.X, Y: c.Y, Cell: cp})
		}
		s.Maps = append(s.Maps, sm)
	}
	w.mu.RUnlock()
	afterCapture()
	// Parents before children, so Load can check each map is opened.
	sort.Slice(s.Maps, func(i, j int) bool {
		a, b := s.Maps[i].Path, s.Maps[j].Path
		if len(a) != len(b) {
			return len(a) < len(b)
		}
		return a < b
	})

	tmp, err := os.CreateTemp(filepath.Dir(file), ".snapshot-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // a no-op after the rename
	zw := gzip.NewWriter(tmp)
	if err := json.NewEncoder(zw).Encode(s); err != nil {
		tmp.Close()
		return err
	}
	if err := zw.Close(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), file)
}

// ErrNoSnapshot is returned by Load when there is no file yet.
var ErrNoSnapshot = errors.New("no snapshot")

// ErrCorrupt is returned by Load when the file isn't a readable snapshot:
// not gzip, a bad checksum, cut short, or not the JSON it should be.
var ErrCorrupt = errors.New("snapshot is corrupt")

// ErrVersion is returned by Load for a snapshot of another format version,
// e.g. one written by a newer release before a rollback. It is not damaged,
// so it must not be thrown away.
var ErrVersion = errors.New("snapshot version not supported")

// corrupt wraps decoding errors as ErrCorrupt and leaves I/O errors alone.
func corrupt(err error) error {
	var syn *json.SyntaxError
	var typ *json.UnmarshalTypeError
	if errors.Is(err, gzip.ErrHeader) || errors.Is(err, gzip.ErrChecksum) ||
		errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF) ||
		errors.As(err, &syn) || errors.As(err, &typ) {
		return fmt.Errorf("%w: %v", ErrCorrupt, err)
	}
	return fmt.Errorf("snapshot: %w", err)
}

// Load reads a snapshot into a new world. The world theme and the cell cap
// come from the deployment, not the file. Maps whose cell above is missing,
// repeats of a map already read, and bad coordinates are skipped and
// counted, not fatal.
func Load(file, theme string, maxCells int) (w *World, skipped int, err error) {
	f, err := os.Open(file)
	if errors.Is(err, os.ErrNotExist) {
		return nil, 0, ErrNoSnapshot
	}
	if err != nil {
		return nil, 0, err
	}
	defer f.Close()
	return load(f, theme, maxCells)
}

// load is Load on an open file (tests feed it failing readers).
func load(r io.Reader, theme string, maxCells int) (w *World, skipped int, err error) {
	zr, err := gzip.NewReader(r)
	if err != nil {
		return nil, 0, corrupt(err)
	}
	dec := json.NewDecoder(zr)
	var s snapshot
	if err := dec.Decode(&s); err != nil {
		return nil, 0, corrupt(err)
	}
	// Only whitespace may follow the snapshot. Reading on to the end also
	// checks the gzip trailer, so a bad checksum is ErrCorrupt and a read
	// error stays an I/O error.
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		if err != nil {
			return nil, 0, corrupt(err)
		}
		return nil, 0, fmt.Errorf("%w: data after the snapshot", ErrCorrupt)
	}
	if s.Version != snapshotVersion {
		return nil, 0, fmt.Errorf("%w: version %d, want %d", ErrVersion, s.Version, snapshotVersion)
	}
	w = New(theme, maxCells)
	for _, sm := range s.Maps {
		p, err := ParsePath(sm.Path)
		if err != nil || !w.opened(p) {
			skipped += len(sm.Cells)
			continue
		}
		key := p.String() // "01,1" and "1,1" are the same map
		if w.maps[key] != nil {
			// A repeat: the first one read stands, and its cells were
			// already counted.
			skipped += len(sm.Cells)
			continue
		}
		m := &gameMap{theme: sm.Theme, themeBy: sm.ThemeBy, cells: map[Coord]*Cell{}}
		if p.Depth() == 0 {
			m.theme, m.themeBy = "", ""
		}
		for _, sc := range sm.Cells {
			c := Coord{sc.X, sc.Y}
			if checkCoord(p, c) != nil || m.cells[c] != nil || sc.Cell.Name == "" {
				skipped++
				continue
			}
			cell := sc.Cell
			m.cells[c] = &cell
			w.count++
		}
		w.maps[key] = m
	}
	return w, skipped, nil
}

// Open loads file. With no file yet it starts an empty world. A corrupt
// file is moved aside as file.broken-<time> and the world starts empty, so
// the next save can't overwrite what's left of it. Anything else (an I/O
// error, a snapshot of another version, a corrupt file that can't be moved)
// is an error: the server must not start, and so must not save over a world
// an operator can still recover.
func Open(file, theme string, maxCells int, log *slog.Logger) (*World, error) {
	w, skipped, err := Load(file, theme, maxCells)
	switch {
	case errors.Is(err, ErrNoSnapshot):
		log.Info("no snapshot yet: an empty world", "file", file)
		return New(theme, maxCells), nil
	case errors.Is(err, ErrCorrupt):
		aside := fmt.Sprintf("%s.broken-%s", file, time.Now().UTC().Format("20060102T150405Z"))
		if rerr := os.Rename(file, aside); rerr != nil {
			return nil, fmt.Errorf("%v, and moving it aside failed: %w", err, rerr)
		}
		log.Error("snapshot corrupt: an empty world", "file", file, "err", err, "kept_as", aside)
		return New(theme, maxCells), nil
	case err != nil:
		return nil, fmt.Errorf("%s: %w (the file is left as it is)", file, err)
	}
	log.Info("snapshot loaded", "file", file, "cells", w.Count(), "skipped", skipped)
	return w, nil
}

// SaveEvery saves the world to file every interval when it has changed, and
// once more when ctx ends.
func (w *World) SaveEvery(ctx context.Context, file string, interval time.Duration, log *slog.Logger) {
	// Rev 0 is the world as New or Load made it, which is what is on disk
	// (or nothing to save). Changes made before SaveEvery started are not.
	var saved uint64
	save := func() {
		rev := w.Rev()
		if rev == saved {
			return
		}
		start := time.Now()
		if err := w.Save(file); err != nil {
			log.Error("saving the snapshot", "file", file, "err", err)
			return
		}
		saved = rev
		log.Info("snapshot saved", "cells", w.Count(), "ms", time.Since(start).Milliseconds())
	}
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			save()
			return
		case <-t.C:
			save()
		}
	}
}
