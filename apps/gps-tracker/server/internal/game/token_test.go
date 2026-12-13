package game

import (
	"strings"
	"testing"
	"time"
)

func TestTeamTokenRoundTrip(t *testing.T) {
	s := NewSigner("secret")
	tok, err := s.IssueTeam("game-1", "czerwony", RoleSeeker)
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.VerifyTeam(tok)
	if err != nil {
		t.Fatalf("VerifyTeam: %v", err)
	}
	want := TeamClaims{GameID: "game-1", TeamID: "czerwony", Role: RoleSeeker}
	if got != want {
		t.Fatalf("claims = %+v, want %+v", got, want)
	}
}

func TestAdminTokenRoundTrip(t *testing.T) {
	s := NewSigner("secret")
	tok, err := s.IssueAdmin()
	if err != nil {
		t.Fatal(err)
	}
	if err := s.VerifyAdmin(tok); err != nil {
		t.Fatalf("VerifyAdmin: %v", err)
	}
}

func TestTokenRejected(t *testing.T) {
	s := NewSigner("secret")
	admin, _ := s.IssueAdmin()
	team, _ := s.IssueTeam("game-1", "czerwony", RoleHider)
	expired, _ := s.sign(claims{Admin: true, Exp: time.Now().Add(-time.Minute).Unix()})
	expiredTeam, _ := s.sign(claims{TeamID: "czerwony", Exp: time.Now().Add(-time.Minute).Unix()})
	noTeam, _ := s.sign(claims{GameID: "game-1", Exp: time.Now().Add(time.Hour).Unix()})
	otherKey, _ := NewSigner("other").IssueAdmin()

	// Swap the payload for one claiming admin, keeping team's signature.
	adminPayload := admin[:strings.LastIndexByte(admin, '.')]
	teamSig := team[strings.LastIndexByte(team, '.')+1:]
	tampered := adminPayload + "." + teamSig

	tests := []struct {
		name      string
		token     string
		wantAdmin bool
		wantTeam  bool
	}{
		{"admin token", admin, true, false},
		{"team token", team, false, true},
		{"expired admin", expired, false, false},
		{"expired team", expiredTeam, false, false},
		{"team claims without team id", noTeam, false, false},
		{"signed with another secret", otherKey, false, false},
		{"tampered payload", tampered, false, false},
		{"empty", "", false, false},
		{"no dot", "abc", false, false},
		{"garbage payload", "!!!." + teamSig, false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := s.VerifyAdmin(tt.token); (err == nil) != tt.wantAdmin {
				t.Errorf("VerifyAdmin err = %v, want ok=%v", err, tt.wantAdmin)
			}
			if _, err := s.VerifyTeam(tt.token); (err == nil) != tt.wantTeam {
				t.Errorf("VerifyTeam err = %v, want ok=%v", err, tt.wantTeam)
			}
		})
	}
}
