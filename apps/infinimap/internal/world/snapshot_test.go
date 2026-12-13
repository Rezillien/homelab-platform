package world

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func filled(t *testing.T) *World {
	t.Helper()
	w := New("Medieval", 100)
	at := time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(w.Set(Path{}, Coord{3, -2}, Cell{Name: "Mill", Emoji: "🌾", Color: "wood", By: "ana", At: at,
		Alts: []Option{{Name: "Farm", Emoji: "🚜", Color: "meadow", Weight: 4}}}))
	must(w.Set(Path{}, Coord{-1000, 7}, Cell{Name: "Lake", Emoji: "🌊", Color: "water", At: at}))
	inner, _ := ParsePath("3,-2")
	must(w.SetTheme(inner, "smugglers", "bo"))
	must(w.Set(inner, Coord{0, 9}, Cell{Name: "Cellar", Emoji: "🕯️", Color: "shadow", At: at}))
	deeper, _ := ParsePath("3,-2/0,9")
	must(w.Set(deeper, Coord{5, 5}, Cell{Name: "Barrel", Emoji: "🛢️", Color: "wood", At: at}))
	return w
}

func TestSnapshotRoundTrip(t *testing.T) {
	w := filled(t)
	file := filepath.Join(t.TempDir(), "world.json.gz")
	if err := w.Save(file); err != nil {
		t.Fatal(err)
	}
	got, skipped, err := Load(file, "Medieval", 100)
	if err != nil || skipped != 0 {
		t.Fatalf("load: %v, skipped %d", err, skipped)
	}
	if got.Count() != 4 {
		t.Fatalf("count %d", got.Count())
	}
	mill := got.Get(Path{}, Coord{3, -2})
	if mill == nil || mill.Name != "Mill" || mill.By != "ana" || len(mill.Alts) != 1 || mill.Alts[0].Weight != 4 ||
		!mill.At.Equal(w.Get(Path{}, Coord{3, -2}).At) {
		t.Fatalf("mill: %+v", mill)
	}
	inner, _ := ParsePath("3,-2")
	if th, by := got.MapTheme(inner); th != "smugglers" || by != "bo" {
		t.Errorf("theme %q by %q", th, by)
	}
	deeper, _ := ParsePath("3,-2/0,9")
	if c := got.Get(deeper, Coord{5, 5}); c == nil || c.Name != "Barrel" {
		t.Errorf("barrel: %+v", c)
	}
	// The loaded world keeps working: the cap and new cells.
	if err := got.Set(Path{}, Coord{3, -2}, Cell{Name: "X"}); err != ErrExists {
		t.Errorf("existing cell: %v", err)
	}
	if err := got.Set(Path{}, Coord{0, 0}, Cell{Name: "Road"}); err != nil {
		t.Errorf("new cell: %v", err)
	}
	// No temporary files left behind.
	entries, _ := os.ReadDir(filepath.Dir(file))
	if len(entries) != 1 {
		t.Errorf("files: %v", entries)
	}
}

func TestSnapshotOrphansSkipped(t *testing.T) {
	// A map whose cell above is missing is dropped, not fatal.
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	zw.Write([]byte(`{"version":1,"maps":[
		{"path":"","cells":[{"x":1,"y":1,"cell":{"name":"Hill"}},{"x":2,"y":2,"cell":{"name":""}}]},
		{"path":"5,5","cells":[{"x":0,"y":0,"cell":{"name":"Orphan"}}]},
		{"path":"1,1","cells":[{"x":11,"y":0,"cell":{"name":"Outside"}},{"x":1,"y":0,"cell":{"name":"Hut"}}]}]}`))
	zw.Close()
	file := filepath.Join(t.TempDir(), "w.gz")
	os.WriteFile(file, buf.Bytes(), 0o600)
	w, skipped, err := Load(file, "T", 10)
	if err != nil {
		t.Fatal(err)
	}
	if w.Count() != 2 || skipped != 3 {
		t.Errorf("count %d skipped %d", w.Count(), skipped)
	}
}

func TestSnapshotDuplicateMapsSkipped(t *testing.T) {
	// A repeated map path (also in another spelling of the same path) is
	// skipped: the first one read stands and its cells count once.
	file := filepath.Join(t.TempDir(), "w.gz")
	os.WriteFile(file, gz(t, `{"version":1,"maps":[
		{"path":"","cells":[{"x":1,"y":1,"cell":{"name":"Hill"}}]},
		{"path":"","cells":[{"x":1,"y":1,"cell":{"name":"Swamp"}},{"x":2,"y":2,"cell":{"name":"Fen"}}]},
		{"path":"1,1","theme":"caves","cells":[{"x":0,"y":0,"cell":{"name":"Hut"}}]},
		{"path":"01,+1","theme":"bogs","cells":[{"x":0,"y":0,"cell":{"name":"Bog"}},{"x":3,"y":3,"cell":{"name":"Reed"}}]}]}`), 0o600)
	w, skipped, err := Load(file, "T", 10)
	if err != nil {
		t.Fatal(err)
	}
	if w.Count() != 2 || skipped != 4 {
		t.Errorf("count %d skipped %d, want 2 and 4", w.Count(), skipped)
	}
	if c := w.Get(Path{}, Coord{1, 1}); c == nil || c.Name != "Hill" {
		t.Errorf("world cell: %+v, want the first map's Hill", c)
	}
	if c := w.Get(Path{}, Coord{2, 2}); c != nil {
		t.Errorf("a cell of the repeated world map was loaded: %+v", c)
	}
	inner, _ := ParsePath("1,1")
	if c := w.Get(inner, Coord{0, 0}); c == nil || c.Name != "Hut" {
		t.Errorf("inner cell: %+v, want Hut", c)
	}
	if c := w.Get(inner, Coord{3, 3}); c != nil {
		t.Errorf("a cell of the repeated inner map was loaded: %+v", c)
	}
	if th, _ := w.MapTheme(inner); th != "caves" {
		t.Errorf("inner theme %q, want caves", th)
	}
	// The count is right for the cap too: 8 more fit in a cap of 10.
	for x := 10; x < 18; x++ {
		if err := w.Set(Path{}, Coord{x, 0}, Cell{Name: "Road"}); err != nil {
			t.Fatalf("cell %d: %v", x, err)
		}
	}
	if w.Count() != 10 {
		t.Errorf("count %d, want 10", w.Count())
	}
}

func TestSnapshotTrailingData(t *testing.T) {
	const doc = `{"version":1,"maps":[{"path":"","cells":[{"x":1,"y":1,"cell":{"name":"Hill"}}]}]}`
	if w, _, err := load(bytes.NewReader(gz(t, doc+"\n \t\r\n")), "T", 10); err != nil || w.Count() != 1 {
		t.Errorf("trailing whitespace: %v", err)
	}
	for _, tail := range []string{" x", "{}", "\n1", "]", "}", doc, `"s"`} {
		_, _, err := load(bytes.NewReader(gz(t, doc+tail)), "T", 10)
		if !errors.Is(err, ErrCorrupt) {
			t.Errorf("tail %q: %v, want ErrCorrupt", tail, err)
		}
	}
}

func TestSnapshotChecksumAndReadErrors(t *testing.T) {
	body := gz(t, `{"version":1,"maps":[]}`+"\n")

	// A bad CRC in the trailer: corrupt.
	bad := append([]byte(nil), body...)
	bad[len(bad)-8] ^= 0xff
	if _, _, err := load(bytes.NewReader(bad), "T", 10); !errors.Is(err, ErrCorrupt) {
		t.Errorf("bad checksum: %v, want ErrCorrupt", err)
	}

	// The JSON is whole but reading the trailer fails: an I/O error, not
	// corrupt, so Open won't move the file aside.
	ioErr := errors.New("disk on fire")
	r := io.MultiReader(bytes.NewReader(body[:len(body)-8]), failing{ioErr})
	_, _, err := load(r, "T", 10)
	if !errors.Is(err, ioErr) || errors.Is(err, ErrCorrupt) {
		t.Errorf("read error: %v, want the I/O error and not ErrCorrupt", err)
	}
}

type failing struct{ err error }

func (f failing) Read([]byte) (int, error) { return 0, f.err }

func TestOpenMissingOrCorrupt(t *testing.T) {
	dir := t.TempDir()
	var logs bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logs, nil))

	w, err := Open(filepath.Join(dir, "none.gz"), "T", 10, log)
	if err != nil || w.Count() != 0 || !strings.Contains(logs.String(), "no snapshot yet") {
		t.Errorf("missing: %v, log %q", err, logs.String())
	}

	for name, body := range map[string][]byte{
		"garbage":   []byte("not gzip at all"),
		"truncated": truncated(t),
		"not json":  gz(t, `{"version":`),
	} {
		logs.Reset()
		file := filepath.Join(dir, name+".gz")
		os.WriteFile(file, body, 0o600)
		w, err := Open(file, "T", 10, log)
		if err != nil || w.Count() != 0 || !strings.Contains(logs.String(), "snapshot corrupt") {
			t.Errorf("%s: %v, log %q", name, err, logs.String())
		}
		if _, err := os.Stat(file); !os.IsNotExist(err) {
			t.Errorf("%s: the broken file should be moved aside", name)
		}
		if m, _ := filepath.Glob(file + ".broken-*"); len(m) != 1 {
			t.Errorf("%s: kept aside: %v", name, m)
		}
	}
}

func TestOpenRefusesWhatItCannotSafelyDiscard(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))

	// Another version (a rollback): an error, and the file stays put.
	dir := t.TempDir()
	file := filepath.Join(dir, "v.gz")
	body := gz(t, `{"version":99,"maps":[]}`)
	os.WriteFile(file, body, 0o600)
	if _, err := Open(file, "T", 10, log); !errors.Is(err, ErrVersion) {
		t.Errorf("version: %v, want ErrVersion", err)
	}
	if got, _ := os.ReadFile(file); !bytes.Equal(got, body) {
		t.Error("version: the file must be left as it is")
	}

	// Corrupt, but it can't be moved aside (read-only directory): an error.
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	ro := t.TempDir()
	file = filepath.Join(ro, "c.gz")
	os.WriteFile(file, []byte("not gzip"), 0o600)
	os.Chmod(ro, 0o500)
	defer os.Chmod(ro, 0o700)
	if _, err := Open(file, "T", 10, log); err == nil {
		t.Error("corrupt and not movable: want an error, not an empty world that would save over it")
	}
	if _, err := os.Stat(file); err != nil {
		t.Errorf("the file must still be there: %v", err)
	}
}

func gz(t *testing.T, s string) []byte {
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	zw.Write([]byte(s))
	zw.Close()
	return buf.Bytes()
}

func truncated(t *testing.T) []byte {
	file := filepath.Join(t.TempDir(), "full.gz")
	if err := filled(t).Save(file); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(file)
	return b[:len(b)-12]
}

func TestSaveEvery(t *testing.T) {
	w := New("T", 10)
	file := filepath.Join(t.TempDir(), "w.gz")
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		w.SaveEvery(ctx, file, 20*time.Millisecond, slog.New(slog.DiscardHandler))
		close(done)
	}()
	time.Sleep(60 * time.Millisecond)
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Error("an unchanged world must not be written")
	}
	w.Set(Path{}, Coord{0, 0}, Cell{Name: "Road"})
	time.Sleep(80 * time.Millisecond)
	if got, _, err := Load(file, "T", 10); err != nil || got.Count() != 1 {
		t.Fatalf("periodic save: %v", err)
	}
	w.Set(Path{}, Coord{1, 0}, Cell{Name: "Hill"})
	cancel() // the shutdown save
	<-done
	if got, _, err := Load(file, "T", 10); err != nil || got.Count() != 2 {
		t.Fatalf("shutdown save: %v %v", got, err)
	}
}

// Changes made before SaveEvery starts are saved too: here by the shutdown
// save, with no change after the start and no tick.
func TestSaveEveryDirtyAtStart(t *testing.T) {
	w := New("T", 10)
	if err := w.Set(Path{}, Coord{0, 0}, Cell{Name: "Road"}); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "w.gz")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	w.SaveEvery(ctx, file, time.Hour, slog.New(slog.DiscardHandler))
	if got, _, err := Load(file, "T", 10); err != nil || got.Count() != 1 {
		t.Fatalf("shutdown save of a world dirty at start: %v", err)
	}
}

// A save that read the world before a removal must not land on disk after
// a save that read it afterwards (the admin API and the periodic saver).
func TestSavesLandInOrder(t *testing.T) {
	w := filled(t)
	file := filepath.Join(t.TempDir(), "world.json.gz")
	captured := make(chan struct{})
	release := make(chan struct{})
	first := true
	afterCapture = func() {
		if first {
			first = false
			close(captured)
			<-release
		}
	}
	defer func() { afterCapture = func() {} }()

	old := make(chan error, 1)
	go func() { old <- w.Save(file) }() // the periodic save, holding the old world
	<-captured
	if _, err := w.Remove(Path{}, Coord{-1000, 7}); err != nil {
		t.Fatal(err)
	}
	admin := make(chan error, 1)
	go func() { admin <- w.Save(file) }() // the admin save after the removal
	select {
	case err := <-admin:
		t.Fatalf("admin save finished before the older save (err %v)", err)
	case <-time.After(50 * time.Millisecond):
	}
	close(release)
	if err := <-old; err != nil {
		t.Fatal(err)
	}
	if err := <-admin; err != nil {
		t.Fatal(err)
	}
	got, _, err := Load(file, "Medieval", 100)
	if err != nil {
		t.Fatal(err)
	}
	if got.Get(Path{}, Coord{-1000, 7}) != nil {
		t.Fatal("the removed cell came back from the snapshot")
	}
}
