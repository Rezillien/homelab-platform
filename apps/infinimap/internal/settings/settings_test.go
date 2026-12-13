package settings

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLoad(t *testing.T) {
	dir := t.TempDir()
	if s, err := Load(dir); err != nil || s != Default {
		t.Fatalf("no file: %+v %v", s, err)
	}
	os.WriteFile(filepath.Join(dir, File), []byte(`{"userInput":false,"cellsPerHour":300,"perIP":{"pending":1}}`), 0o644)
	s, err := Load(dir)
	if err != nil || s.UserInput || s.CellsPerHour != 300 || s.PerIP.Pending != 1 || s.ChoiceSeconds != 30 {
		t.Fatalf("partial file over the defaults: %+v %v", s, err)
	}
	for _, bad := range []string{`{"choiceSeconds":1}`, `{"perIP":{"pending":0}}`, `{"cellsPerHour":-1}`, `{"typo":1}`, `not json`} {
		os.WriteFile(filepath.Join(dir, File), []byte(bad), 0o644)
		if _, err := Load(dir); err == nil {
			t.Errorf("%s: want an error", bad)
		}
	}
}

func TestWatch(t *testing.T) {
	defer Use(Default)
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go Watch(ctx, dir, 20*time.Millisecond, slog.New(slog.NewTextHandler(io.Discard, nil)))
	os.WriteFile(filepath.Join(dir, File), []byte(`{"userInput":false}`), 0o644)
	wait := func(cond func(Settings) bool) {
		t.Helper()
		for range 100 {
			if cond(Get()) {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("settings never changed: %+v", Get())
	}
	wait(func(s Settings) bool { return !s.UserInput })
	os.WriteFile(filepath.Join(dir, File), []byte(`{"choiceSeconds":0}`), 0o644)
	time.Sleep(80 * time.Millisecond)
	if Get().UserInput {
		t.Error("a broken file replaced the settings")
	}
}
