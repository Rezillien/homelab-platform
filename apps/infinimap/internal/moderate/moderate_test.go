package moderate

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestAllowed(t *testing.T) {
	for _, s := range []string{
		"smugglers and fog", "Scunthorpe", "Cockerel farm", "rapeseed fields", "a canal", "Shiitake grove",
		"Pedal boats", "Isis temple", "spice market", "Kurort", "Szmaragdowe wzgórza", "class of mages",
		"Huta szkła", "Fagot player", "", "🌲 forest 🌲",
	} {
		if !Allowed(s) {
			t.Errorf("%q should be allowed", s)
		}
	}
	for _, s := range []string{
		"fuck", "FUCK this", "f u c k", "f.u.c.k", "fuuuuck", "sh1t", "faggggot", "whatthefuck", "motherfucker",
		"shit", "$hit", "kurwa", "KURWA mać", "skurwysyn", "spierdalaj", "pierdolony las",
		"chujowo", "Hitler's bunker", "n1gger", "pizda", "zjeb",
	} {
		if Allowed(s) {
			t.Errorf("%q should be blocked", s)
		}
	}
}

func TestExtraWordsLive(t *testing.T) {
	t.Cleanup(func() { use(nil) })
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, File), []byte("# extra\nbanana*\n\n*grape*\nx\n"), 0o644)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go Watch(ctx, dir, 10*time.Millisecond, slog.New(slog.NewTextHandler(io.Discard, nil)))
	deadline := time.Now().Add(time.Second)
	for Allowed("bananas") && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if Allowed("bananas") || Allowed("bigrapes") || !Allowed("x marks") || Allowed("fuck") {
		t.Error("extra words: stem and anywhere entries; one-letter entries ignored; builtin kept")
	}
	os.Remove(filepath.Join(dir, File))
	deadline = time.Now().Add(time.Second)
	for !Allowed("bananas") && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if !Allowed("bananas") {
		t.Error("removing the file drops the extra words")
	}
}
