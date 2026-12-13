package game

import (
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"testing"
)

// A tracker has at most one owner, whichever path assigns it.

func owners(s *Store, trackerID string) []string {
	g, _ := s.CurrentGame()
	var out []string
	for _, t := range g.Teams {
		for _, id := range t.TrackerIDs {
			if id == trackerID {
				out = append(out, t.ID)
			}
		}
	}
	return out
}

func newGame(t *testing.T) (*Store, string) {
	t.Helper()
	s, path := openStore(t)
	if _, err := s.CreateGame("g", ModeHotCold, 0); err != nil {
		t.Fatal(err)
	}
	return s, path
}

func TestAssignIsAMove(t *testing.T) {
	s, _ := newGame(t)
	if _, err := s.AssignTracker("czerwony", "t1"); err != nil {
		t.Fatal(err)
	}
	team, err := s.AssignTracker("zielony", "t1")
	if err != nil {
		t.Fatal(err)
	}
	if got := owners(s, "t1"); len(got) != 1 || got[0] != "zielony" {
		t.Fatalf("owners after the move = %v, want [zielony]", got)
	}
	if len(team.TrackerIDs) != 1 || team.TrackerIDs[0] != "t1" {
		t.Fatalf("returned team = %+v", team)
	}
	if found, _ := s.FindTeamByTracker("t1"); found.ID != "zielony" {
		t.Fatalf("FindTeamByTracker = %s", found.ID)
	}

	// A retried request changes nothing.
	for i := 0; i < 3; i++ {
		if _, err := s.AssignTracker("zielony", "t1"); err != nil {
			t.Fatal(err)
		}
	}
	if tm, _ := s.Team("zielony"); len(tm.TrackerIDs) != 1 {
		t.Fatalf("retries duplicated the tracker: %v", tm.TrackerIDs)
	}
}

func TestEmptyIDsAreRejected(t *testing.T) {
	s, _ := newGame(t)
	for _, c := range [][2]string{{"", "t1"}, {"czerwony", ""}} {
		if _, err := s.AssignTracker(c[0], c[1]); !errors.Is(err, ErrEmptyID) {
			t.Fatalf("AssignTracker(%q, %q) = %v, want ErrEmptyID", c[0], c[1], err)
		}
		if _, err := s.UnassignTracker(c[0], c[1]); !errors.Is(err, ErrEmptyID) {
			t.Fatalf("UnassignTracker(%q, %q) = %v, want ErrEmptyID", c[0], c[1], err)
		}
	}
	if _, err := s.AssignTracker("nope", "t1"); !errors.Is(err, ErrUnknownTeam) {
		t.Fatalf("unknown team: %v", err)
	}
}

func TestHintsOnlyFillUnownedTrackers(t *testing.T) {
	s, _ := newGame(t)
	if _, err := s.AssignTracker("czerwony", "t1"); err != nil {
		t.Fatal(err)
	}
	s.AutoAssignIfUnassigned("t1", "zielony") // owned: the hint is remembered, not applied
	s.AutoAssignIfUnassigned("t2", "zielony") // unowned: applied
	s.AutoAssignIfUnassigned("t3", "nope")    // unknown team: ignored
	if got := owners(s, "t1"); len(got) != 1 || got[0] != "czerwony" {
		t.Fatalf("t1 owners = %v", got)
	}
	if got := owners(s, "t2"); len(got) != 1 || got[0] != "zielony" {
		t.Fatalf("t2 owners = %v", got)
	}
	// The admin frees t1; the bulk button then applies its remembered hint.
	if _, err := s.UnassignTracker("czerwony", "t1"); err != nil {
		t.Fatal(err)
	}
	if n := s.AutoAssignAll(); n != 1 {
		t.Fatalf("AutoAssignAll placed %d, want 1 (t1)", n)
	}
	if got := owners(s, "t1"); len(got) != 1 || got[0] != "zielony" {
		t.Fatalf("t1 owners after AutoAssignAll = %v", got)
	}
}

func TestConcurrentHintsPickOneOwner(t *testing.T) {
	teams := []string{"czerwony", "zielony", "niebieski", "zolty"}
	for round := 0; round < 20; round++ {
		s, _ := newGame(t)
		id := fmt.Sprintf("t%d", round)
		var wg sync.WaitGroup
		for i := 0; i < 16; i++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				if i%4 == 3 {
					s.AutoAssignAll()
					return
				}
				s.AutoAssignIfUnassigned(id, teams[i%len(teams)])
			}(i)
		}
		wg.Wait()
		if got := owners(s, id); len(got) != 1 {
			t.Fatalf("round %d: %s owned by %v, want exactly one team", round, id, got)
		}
	}
}

// A database from before a planned change can list a tracker on two teams. Opening
// it keeps the owner the old first-match lookup returned, and stores that.
func TestDuplicatesAreNormalizedOnLoad(t *testing.T) {
	s, path := newGame(t)
	g, _ := s.CurrentGame()
	g.Teams[0].TrackerIDs = []string{"t1", "t2"}
	g.Teams[2].TrackerIDs = []string{"t1", "t3", "t3"}
	data, _ := json.Marshal(g)
	if err := s.writeSQL(string(data)); err != nil {
		t.Fatal(err)
	}
	s.Close()

	for round := 1; round <= 2; round++ {
		r, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		for id, want := range map[string]string{"t1": "czerwony", "t2": "czerwony", "t3": "niebieski"} {
			if got := owners(r, id); len(got) != 1 || got[0] != want {
				t.Fatalf("open %d: %s owned by %v, want [%s]", round, id, got, want)
			}
		}
		r.Close()
	}
}
