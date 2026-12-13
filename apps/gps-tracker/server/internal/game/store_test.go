package game

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"reflect"
	"testing"
)

// A change is built on a detached candidate, persisted, and only
// then published. A failed save leaves the previous commit everywhere, and
// nothing a caller gets back aliases the stored game.

func openStore(t *testing.T) (*Store, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "game.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s, path
}

func encode(t *testing.T, g Game) string {
	t.Helper()
	b, err := json.Marshal(g)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// reopened is the game a fresh Store reads back from path.
func reopened(t *testing.T, path string) string {
	t.Helper()
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	g, ok := s.CurrentGame()
	if !ok {
		t.Fatal("no game on disk")
	}
	return encode(t, g)
}

var errDisk = errors.New("disk full")

func TestFailedChangesLeaveTheLastCommit(t *testing.T) {
	s, path := openStore(t)
	if _, err := s.CreateGame("first", ModeHotCold, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AssignTracker("czerwony", "t1"); err != nil {
		t.Fatal(err)
	}
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	committed, _ := s.CurrentGame()
	want := encode(t, committed)

	s.write = func(string) error { return errDisk }
	failures := map[string]func() error{
		"create":  func() error { _, err := s.CreateGame("second", ModeHotCold, 0); return err },
		"assign":  func() error { _, err := s.AssignTracker("zielony", "t2"); return err },
		"move":    func() error { _, err := s.UnassignTracker("czerwony", "t1"); return err },
		"role":    func() error { _, err := s.UpdateTeam("czerwony", func(t *Team) { t.Role = RoleHider }); return err },
		"rename":  func() error { _, err := s.UpdateGame("renamed", ModeHotCold, 0); return err },
		"end":     s.End,
		"restart": s.Restart,
	}
	for name, f := range failures {
		if err := f(); !errors.Is(err, errDisk) {
			t.Fatalf("%s: err = %v, want the injected failure", name, err)
		}
		cur, _ := s.CurrentGame()
		if got := encode(t, cur); got != want {
			t.Fatalf("%s: a failed save changed the current game:\nwant %s\ngot  %s", name, want, got)
		}
		if _, ok := s.FindTeamByTracker("t2"); ok {
			t.Fatalf("%s: a failed assign is visible", name)
		}
	}
	if got := reopened(t, path); got != want {
		t.Fatalf("reopened game isn't the last commit:\nwant %s\ngot  %s", want, got)
	}

	// Writes work again: the next change builds on the last commit.
	s.write = s.writeSQL
	if _, err := s.AssignTracker("zielony", "t2"); err != nil {
		t.Fatal(err)
	}
	cur, _ := s.CurrentGame()
	if cur.ID != committed.ID || cur.Status != StatusActive {
		t.Fatalf("after recovery: %+v", cur)
	}
}

func TestReturnedGamesAreDetached(t *testing.T) {
	s, _ := openStore(t)
	if _, err := s.CreateGame("g", ModeHotCold, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AssignTracker("czerwony", "t1"); err != nil {
		t.Fatal(err)
	}
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	before, _ := s.CurrentGame()
	want := encode(t, before)

	// Scribble on everything handed out.
	g, _ := s.CurrentGame()
	g.Teams[0].TrackerIDs[0] = "scribbled"
	g.Teams[0].Role = "scribbled"
	*g.StartedAt = g.StartedAt.AddDate(-1, 0, 0)
	tm, _ := s.Team("czerwony")
	tm.TrackerIDs[0] = "scribbled"
	found, _ := s.FindTeamByTracker("t1")
	found.TrackerIDs[0] = "scribbled"
	upd, _ := s.UpdateTeam("czerwony", func(*Team) {})
	upd.TrackerIDs[0] = "scribbled"
	assigned, _ := s.AssignTracker("zielony", "t2")
	assigned.TrackerIDs[0] = "scribbled"

	after, _ := s.CurrentGame()
	after.Teams[1].TrackerIDs = nil // t2 is a real change; compare the rest
	before.Teams[1].TrackerIDs = nil
	if !reflect.DeepEqual(encode(t, before), encode(t, after)) {
		t.Fatalf("a returned value aliased the store:\nwant %s\ngot  %s", want, encode(t, after))
	}
}
