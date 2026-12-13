// Package game holds the single active game's configuration: its mode,
// teams, which physical trackers belong to which team, and team join
// passwords. Persisted to SQLite (unlike tracker.Store/fog.Store, which
// are pure in-memory) because this is operator-authored setup, not live
// sensor data -- losing it on a restart mid-session would mean
// reprinting every QR code and re-telling everyone their password.
package game

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	_ "modernc.org/sqlite"
)

const (
	ModeFog      = "fog"
	ModeHotCold  = "hotcold"
	ModeThermo   = "thermo"
	ModeLocatoon = "locatoon"

	StatusSetup  = "setup"
	StatusActive = "active"
	StatusEnded  = "ended"

	// RoleDisabled is a preset team sitting out of the current round --
	// FindTeamByTracker/trap eligibility treat it exactly like RoleSeeker
	// (see fog.Store.Apply's isHider param), there's no separate carve-out
	// for it. Locatoon mode (which has no seeker/hider distinction at all)
	// reuses it the same way: any role other than RoleDisabled means "this
	// team is playing" (see api.applyLocatoon).
	RoleDisabled = "disabled"
	RoleSeeker   = "seeker"
	RoleHider    = "hider"

	// DefaultPowerCooldownSeconds is Game.PowerCooldownSeconds' value for
	// a game created without specifying one explicitly.
	DefaultPowerCooldownSeconds = 60
)

func ValidMode(m string) bool {
	return m == ModeFog || m == ModeHotCold || m == ModeThermo || m == ModeLocatoon
}

func ValidRole(r string) bool {
	return r == RoleDisabled || r == RoleSeeker || r == RoleHider
}

// Team is one of four fixed preset sides (see presetTeams) in the current
// game: a name and color assigned at Go build time, plus a role and
// tracker roster the operator sets per game. Unlike Mode, Role has no
// game-level validation in CreateGame -- every preset team starts
// RoleDisabled and the operator assigns seeker/hider per team afterward
// (see handleAdminUpdateTeam).
type Team struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Color      string   `json:"color"`
	Role       string   `json:"role"`
	Password   string   `json:"password"` // plaintext -- see Store's doc. Empty for every preset team (see ValidateTeamPassword) until a real per-team password is reintroduced.
	TrackerIDs []string `json:"trackerIds"`
}

// presetTeams are the four fixed sides every game starts with -- team
// registration isn't operator-authored anymore (contrast the old
// AddTeam/RemoveTeam, which this replaces): the roster is always exactly
// these four, and the operator's only job is assigning each a role and a
// tracker roster. IDs are ASCII slugs (used in join URLs and WS/API
// payloads); Name is the Polish display form.
var presetTeams = []struct{ id, name, color string }{
	{"czerwony", "Czerwony", "#dc2626"},
	{"zielony", "Zielony", "#16a34a"},
	{"niebieski", "Niebieski", "#2563eb"},
	{"zolty", "Żółty", "#eab308"},
}

func newPresetTeams() []Team {
	teams := make([]Team, len(presetTeams))
	for i, p := range presetTeams {
		teams[i] = Team{ID: p.id, Name: p.name, Color: p.color, Role: RoleDisabled, TrackerIDs: []string{}}
	}
	return teams
}

// Game is the single currently-configured session. There is only ever one
// -- creating a new one replaces it (see Store.CreateGame).
type Game struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Mode   string `json:"mode"`
	Status string `json:"status"`
	Teams  []Team `json:"teams"`
	// PowerCooldownSeconds is how long a team must wait between locatoon
	// mode power uses (see internal/locatoon) -- meaningless for every
	// other mode, but always present (defaulted in CreateGame/UpdateGame)
	// rather than omitted for non-locatoon games, so switching a game's
	// mode to locatoon later doesn't leave it at a zero-value cooldown.
	PowerCooldownSeconds int        `json:"powerCooldownSeconds"`
	CreatedAt            time.Time  `json:"createdAt"`
	StartedAt            *time.Time `json:"startedAt,omitempty"`
	EndedAt              *time.Time `json:"endedAt,omitempty"`
}

// Errors the API maps to status codes.
var (
	ErrNoGame      = errors.New("no game configured")
	ErrUnknownTeam = errors.New("unknown team")
	ErrEmptyID     = errors.New("team and tracker IDs are required")
)

// Store holds the current game in memory and persists it to SQLite as a
// single JSON blob on every write. A relational schema (teams table,
// trackers table, ...) isn't worth it for "one row, loaded and saved
// whole, never queried in SQL" -- the in-memory Game is always the
// complete picture.
//
// Team passwords are stored in plaintext: they're a low-stakes shared
// secret (same tier as the Mosquitto/Ansible credentials already handled
// this way elsewhere in this project), and the admin page needs to be
// able to redisplay one to reprint a lost QR code or repeat it verbally,
// which a hash wouldn't allow.
type Store struct {
	mu   sync.RWMutex
	game *Game
	sql  *sql.DB
	// hints is a best-effort remembered device-reported team per tracker
	// (see AutoAssignIfUnassigned's doc), keyed by tracker ID -- unlike
	// Game.Teams[].TrackerIDs, this is pure in-memory bookkeeping, not
	// persisted, so a tracker that hasn't reported since a restart has no
	// hint to auto-assign from until it reports again.
	hints map[string]string
	// write stores one encoded game; tests swap it to inject a failure.
	write func(data string) error
}

const schema = `
CREATE TABLE IF NOT EXISTS game_state (
	id   INTEGER PRIMARY KEY CHECK (id = 1),
	data TEXT NOT NULL
);
`

// Open creates (if needed) and opens the SQLite database at path, loading
// any previously-saved game.
func Open(path string) (*Store, error) {
	if dir := filepath.Dir(path); dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fmt.Errorf("create game db dir: %w", err)
		}
	}

	sqlDB, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("open game db: %w", err)
	}
	sqlDB.SetMaxOpenConns(1) // SQLite tolerates only one writer

	if _, err := sqlDB.Exec(schema); err != nil {
		sqlDB.Close()
		return nil, fmt.Errorf("create game schema: %w", err)
	}

	s := &Store{sql: sqlDB}
	s.write = s.writeSQL
	if err := s.load(); err != nil {
		sqlDB.Close()
		return nil, fmt.Errorf("load game: %w", err)
	}
	return s, nil
}

func (s *Store) load() error {
	var data string
	err := s.sql.QueryRow(`SELECT data FROM game_state WHERE id = 1`).Scan(&data)
	if err == sql.ErrNoRows {
		return nil // no game configured yet
	}
	if err != nil {
		return err
	}
	var g Game
	if err := json.Unmarshal([]byte(data), &g); err != nil {
		return err
	}
	// Before a planned change a tracker could end up on two teams. Keep the owner
	// the old first-match lookup (FindTeamByTracker) gave, and store that.
	if dedupe(&g) {
		data, err := json.Marshal(&g)
		if err != nil {
			return err
		}
		if err := s.writeSQL(string(data)); err != nil {
			return fmt.Errorf("store the de-duplicated rosters: %w", err)
		}
	}
	s.game = &g
	return nil
}

// dedupe leaves each tracker on the first team (in team order) that lists
// it, once. It reports whether anything changed.
func dedupe(g *Game) bool {
	seen := map[string]bool{}
	changed := false
	for i := range g.Teams {
		out := g.Teams[i].TrackerIDs[:0]
		for _, id := range g.Teams[i].TrackerIDs {
			if seen[id] {
				changed = true
				continue
			}
			seen[id] = true
			out = append(out, id)
		}
		g.Teams[i].TrackerIDs = out
	}
	return changed
}

// owner is the index of the team that has trackerID, or -1. Callers hold s.mu.
func owner(g *Game, trackerID string) int {
	for i, t := range g.Teams {
		for _, id := range t.TrackerIDs {
			if id == trackerID {
				return i
			}
		}
	}
	return -1
}

func teamIndex(g *Game, teamID string) int {
	for i, t := range g.Teams {
		if t.ID == teamID {
			return i
		}
	}
	return -1
}

func without(ids []string, trackerID string) []string {
	out := ids[:0]
	for _, id := range ids {
		if id != trackerID {
			out = append(out, id)
		}
	}
	return out
}

// Every change follows one rule: build a detached candidate,
// persist it, and only then make it the current game. A failed save leaves
// the previous commit in place, in memory and on disk, and nothing a caller
// got back shares slices with the stored game.

// clone deep-copies g: teams, rosters and the lifecycle times.
func clone(g *Game) *Game {
	if g == nil {
		return nil
	}
	c := *g
	c.Teams = make([]Team, len(g.Teams))
	for i, t := range g.Teams {
		c.Teams[i] = cloneTeam(t)
	}
	if g.StartedAt != nil {
		t := *g.StartedAt
		c.StartedAt = &t
	}
	if g.EndedAt != nil {
		t := *g.EndedAt
		c.EndedAt = &t
	}
	return &c
}

// cloneTeam copies a team. The roster copy is never nil, so an empty team
// still serializes as "trackerIds": [] (the admin page iterates it).
func cloneTeam(t Team) Team {
	t.TrackerIDs = append(make([]string, 0, len(t.TrackerIDs)), t.TrackerIDs...)
	return t
}

// commit persists candidate and, only if that worked, makes it the current
// game. Callers hold s.mu.
func (s *Store) commit(candidate *Game) error {
	data, err := json.Marshal(candidate)
	if err != nil {
		return err
	}
	if err := s.write(string(data)); err != nil {
		return fmt.Errorf("save game: %w", err)
	}
	s.game = candidate
	return nil
}

func (s *Store) writeSQL(data string) error {
	_, err := s.sql.Exec(
		`INSERT INTO game_state (id, data) VALUES (1, ?)
		 ON CONFLICT(id) DO UPDATE SET data = excluded.data`,
		data,
	)
	return err
}

// change applies mutate to a detached copy of the current game and commits
// it. Callers hold s.mu.
func (s *Store) change(mutate func(*Game) error) (*Game, error) {
	if s.game == nil {
		return nil, ErrNoGame
	}
	cand := clone(s.game)
	if err := mutate(cand); err != nil {
		return nil, err
	}
	if err := s.commit(cand); err != nil {
		return nil, err
	}
	return cand, nil
}

// CreateGame replaces whatever game previously existed with a fresh one in
// StatusSetup, seeded with the four preset teams (see presetTeams), all
// RoleDisabled and with no trackers assigned yet. powerCooldownSeconds <= 0
// falls back to DefaultPowerCooldownSeconds -- callers that don't care
// about locatoon mode (i.e. every other mode) can just pass 0.
func (s *Store) CreateGame(name, mode string, powerCooldownSeconds int) (Game, error) {
	if name == "" {
		return Game{}, fmt.Errorf("name is required")
	}
	if !ValidMode(mode) {
		return Game{}, fmt.Errorf("invalid mode: %s", mode)
	}
	if powerCooldownSeconds <= 0 {
		powerCooldownSeconds = DefaultPowerCooldownSeconds
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	cand := &Game{
		ID:                   newID("game"),
		Name:                 name,
		Mode:                 mode,
		Status:               StatusSetup,
		Teams:                newPresetTeams(),
		PowerCooldownSeconds: powerCooldownSeconds,
		CreatedAt:            time.Now().UTC(),
	}
	if err := s.commit(cand); err != nil {
		return Game{}, err
	}
	return *clone(cand), nil
}

// CurrentGame returns the configured game, if any.
func (s *Store) CurrentGame() (Game, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.game == nil {
		return Game{}, false
	}
	return *clone(s.game), true
}

func (s *Store) Start() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.change(func(g *Game) error {
		now := time.Now().UTC()
		g.Status = StatusActive
		g.StartedAt = &now
		return nil
	})
	return err
}

func (s *Store) End() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.change(func(g *Game) error {
		now := time.Now().UTC()
		g.Status = StatusEnded
		g.EndedAt = &now
		return nil
	})
	return err
}

// Restart puts the current game back into StatusSetup and clears its
// start/end timestamps, but leaves teams, passwords, and tracker
// assignments untouched -- unlike CreateGame, which replaces the game
// entirely, this is for rerunning the same session without re-registering
// every team.
func (s *Store) Restart() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.change(func(g *Game) error {
		g.Status = StatusSetup
		g.StartedAt = nil
		g.EndedAt = nil
		return nil
	})
	return err
}

// UpdateGame renames the current game, switches its mode, and/or changes
// its locatoon power cooldown in place, leaving teams, status, and
// timestamps untouched -- unlike CreateGame, which replaces the whole
// game. Same powerCooldownSeconds <= 0 fallback as CreateGame.
func (s *Store) UpdateGame(name, mode string, powerCooldownSeconds int) (Game, error) {
	if name == "" {
		return Game{}, fmt.Errorf("name is required")
	}
	if !ValidMode(mode) {
		return Game{}, fmt.Errorf("invalid mode: %s", mode)
	}
	if powerCooldownSeconds <= 0 {
		powerCooldownSeconds = DefaultPowerCooldownSeconds
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	g, err := s.change(func(g *Game) error {
		g.Name = name
		g.Mode = mode
		g.PowerCooldownSeconds = powerCooldownSeconds
		return nil
	})
	if err != nil {
		return Game{}, err
	}
	return *clone(g), nil
}

// UpdateTeam applies mutate to the team identified by id and persists the
// result.
func (s *Store) UpdateTeam(id string, mutate func(*Team)) (Team, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out Team
	_, err := s.change(func(g *Game) error {
		for i := range g.Teams {
			if g.Teams[i].ID == id {
				mutate(&g.Teams[i])
				out = cloneTeam(g.Teams[i])
				return nil
			}
		}
		return fmt.Errorf("%w: %s", ErrUnknownTeam, id)
	})
	if err != nil {
		return Team{}, err
	}
	return out, nil
}

// AssignTracker puts trackerID on teamID's roster and takes it off any
// other team's, in one commit: a tracker has at most one owner,
// so an explicit assignment is a move. Assigning it where it already is
// changes nothing, so a retried request is harmless.
func (s *Store) AssignTracker(teamID, trackerID string) (Team, error) {
	if teamID == "" || trackerID == "" {
		return Team{}, ErrEmptyID
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var out Team
	_, err := s.change(func(g *Game) error {
		dst := teamIndex(g, teamID)
		if dst < 0 {
			return fmt.Errorf("%w: %s", ErrUnknownTeam, teamID)
		}
		if owner(g, trackerID) != dst {
			for i := range g.Teams {
				g.Teams[i].TrackerIDs = without(g.Teams[i].TrackerIDs, trackerID)
			}
			g.Teams[dst].TrackerIDs = append(g.Teams[dst].TrackerIDs, trackerID)
		}
		out = cloneTeam(g.Teams[dst])
		return nil
	})
	if err != nil {
		return Team{}, err
	}
	return out, nil
}

// AutoAssignIfUnassigned assigns trackerID to teamID -- a team hint a
// physical tracker can now report with every position (set on the device
// itself via a Cardputer LoRa config push; see the ../gps-tracker repo's
// t-beam/src/configManagement/RuntimeConfig.h's team field, threaded
// through to the ingest payload's "team" key -- see handlers.go's
// api.Report, which both ingest paths share) -- but only if trackerID
// doesn't already belong to a team in the current game. A device-side
// default never overrides an existing (e.g. operator-made) assignment; it
// only fills in a tracker nobody's placed anywhere yet. Silently does
// nothing for an empty teamID, an unrecognized one, or no game configured
// -- an ingest report's own success must never depend on this hint being
// well-formed. Always remembers the hint first regardless of whether it
// ends up assigning anything, so a later AutoAssignAll (the admin "Auto
// assign" button) can still catch up a tracker that reported before the
// operator got around to clicking it.
func (s *Store) AutoAssignIfUnassigned(trackerID, teamID string) {
	if teamID == "" || trackerID == "" {
		return
	}
	// One lock for remember, check and assign: two reports with
	// different hints can't both find the tracker unowned.
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.hints == nil {
		s.hints = make(map[string]string)
	}
	s.hints[trackerID] = teamID
	if s.game == nil || owner(s.game, trackerID) >= 0 || teamIndex(s.game, teamID) < 0 {
		return
	}
	_, _ = s.change(func(g *Game) error { // best-effort; see doc above for why errors here are ignored
		i := teamIndex(g, teamID)
		g.Teams[i].TrackerIDs = append(g.Teams[i].TrackerIDs, trackerID)
		return nil
	})
}

// AutoAssignAll applies every remembered device-reported team hint (see
// AutoAssignIfUnassigned) to whichever of those trackers still isn't on a
// team -- the bulk, on-demand counterpart for the admin "Auto assign"
// button: catches up trackers that already reported (and so had their
// hint remembered) before the operator got around to assigning them,
// without needing another location report to trigger it. Returns how many
// trackers it actually placed.
func (s *Store) AutoAssignAll() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.game == nil {
		return 0
	}
	assigned := 0
	_, err := s.change(func(g *Game) error {
		ids := make([]string, 0, len(s.hints))
		for id := range s.hints {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		for _, trackerID := range ids {
			i := teamIndex(g, s.hints[trackerID])
			if i < 0 || owner(g, trackerID) >= 0 {
				continue
			}
			g.Teams[i].TrackerIDs = append(g.Teams[i].TrackerIDs, trackerID)
			assigned++
		}
		return nil
	})
	if err != nil {
		return 0
	}
	return assigned
}

func (s *Store) UnassignTracker(teamID, trackerID string) (Team, error) {
	if teamID == "" || trackerID == "" {
		return Team{}, ErrEmptyID
	}
	return s.UpdateTeam(teamID, func(t *Team) {
		t.TrackerIDs = without(t.TrackerIDs, trackerID)
	})
}

// Team looks up a team by ID in the current game.
func (s *Store) Team(teamID string) (Team, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.game == nil {
		return Team{}, false
	}
	for _, t := range s.game.Teams {
		if t.ID == teamID {
			return cloneTeam(t), true
		}
	}
	return Team{}, false
}

// FindTeamByTracker returns the team trackerID is assigned to in the
// current game, if any. The one lookup everything else in this feature
// hangs off of: WS broadcast filtering (hub.go), hot/cold's opponent
// distance, and authorizing draw/trigger actions all ask "whose tracker is
// this" through here.
func (s *Store) FindTeamByTracker(trackerID string) (Team, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.game == nil {
		return Team{}, false
	}
	for _, t := range s.game.Teams {
		for _, id := range t.TrackerIDs {
			if id == trackerID {
				return cloneTeam(t), true
			}
		}
	}
	return Team{}, false
}

// ValidateTeamPassword checks a join attempt, returning the team on
// success. A team with no password configured (every preset team, for
// now -- see Team.Password's doc) accepts any join attempt regardless of
// what was submitted; teams aren't operator-created anymore so there's
// nowhere left to set one, this just makes that explicit rather than
// permanently locking every team out.
func (s *Store) ValidateTeamPassword(teamID, password string) (Team, bool) {
	t, ok := s.Team(teamID)
	if !ok {
		return Team{}, false
	}
	if t.Password == "" {
		return t, true
	}
	if password == "" || t.Password != password {
		return Team{}, false
	}
	return t, true
}

func (s *Store) Close() error {
	return s.sql.Close()
}

func newID(prefix string) string {
	return fmt.Sprintf("%s-%d", prefix, time.Now().UnixNano())
}
