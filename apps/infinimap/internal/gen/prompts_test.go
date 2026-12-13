package gen

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"infinimap/internal/world"
)

func TestUseAddsPaletteAndCompactRule(t *testing.T) {
	defer Use(Default)
	v := Version()
	Use(Prompts{System: "You map a cyberpunk city.", Scale: []string{"One cell is a block."}})
	sys := SystemMessage()
	if !strings.HasPrefix(sys, "You map a cyberpunk city.") || !strings.Contains(sys, "water: rivers") ||
		!strings.HasSuffix(sys, compactRule) {
		t.Errorf("system message:\n%s", sys)
	}
	if Version() == v {
		t.Error("Use must change the version")
	}
	// Deeper maps than the scale has lines reuse the last one.
	p := Prompt(world.Context{WorldTheme: "x", Ancestors: make([]world.Ancestor, 3)}, "")
	if !strings.Contains(p, "One cell is a block.") {
		t.Errorf("prompt:\n%s", p)
	}
}

func TestLoad(t *testing.T) {
	dir := t.TempDir()
	if p, err := Load(dir); err != nil || !same(p, Default) {
		t.Fatalf("empty dir: %v", err)
	}
	os.WriteFile(filepath.Join(dir, SystemFile), []byte("Space station.\n{{PALETTE}}\n"), 0o644)
	os.WriteFile(filepath.Join(dir, ScaleFile), []byte("\nDeck\n  Room  \n"), 0o644)
	p, err := Load(dir)
	if err != nil || p.System != "Space station.\n{{PALETTE}}\n" || strings.Join(p.Scale, "|") != "Deck|Room" {
		t.Fatalf("Load = %+v, %v", p, err)
	}
	os.WriteFile(filepath.Join(dir, ScaleFile), []byte("\n \n"), 0o644)
	if _, err := Load(dir); err == nil {
		t.Error("a blank scale file must be refused")
	}
}

func TestWatch(t *testing.T) {
	defer Use(Default)
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, SystemFile), []byte("Version one."), 0o644)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go Watch(ctx, dir, 20*time.Millisecond, slog.New(slog.NewTextHandler(io.Discard, nil)))
	wait := func(want string) {
		t.Helper()
		for range 100 {
			if strings.HasPrefix(SystemMessage(), want) {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("system message never became %q", want)
	}
	wait("Version one.")
	os.WriteFile(filepath.Join(dir, SystemFile), []byte("Version two."), 0o644)
	wait("Version two.")
	// A broken edit keeps the last good prompt.
	os.WriteFile(filepath.Join(dir, SystemFile), []byte("   "), 0o644)
	time.Sleep(80 * time.Millisecond)
	if !strings.HasPrefix(SystemMessage(), "Version two.") {
		t.Error("an empty file replaced the prompt")
	}
}
