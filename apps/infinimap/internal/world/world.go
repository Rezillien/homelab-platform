// Package world holds the Infinimap world in memory: an unbounded world map
// of cells addressed by X:Y, and 10×10 inner maps under any generated
// cell, down to MaxDepth levels.
//
// A map is named by its path from the world: "" is the world, "12,-3" the
// inside of world cell 12:-3, "12,-3/4,7" the inside of cell 4:7 on that
// map. All methods are safe for concurrent use.
package world

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// InnerSize is the width and height of every inner map.
	InnerSize = 10
	// MaxDepth is how many inner levels exist below the world.
	MaxDepth = 4
	// WorldLimit bounds world coordinates, so they stay small integers.
	WorldLimit = 1_000_000_000
)

var (
	ErrBadPath   = errors.New("bad map path")
	ErrBadCoord  = errors.New("coordinates outside the map")
	ErrNoParent  = errors.New("the cell above this map hasn't been generated")
	ErrExists    = errors.New("the cell is already generated")
	ErrFull      = errors.New("the world is full")
	ErrThemeSet  = errors.New("this map already has a theme")
	ErrTooLarge  = errors.New("the area asked for is too large")
	ErrNotInMap  = errors.New("no such cell")
	ErrMaxDepth  = errors.New("maps go only 4 levels deep")
	ErrNoThemeOK = errors.New("the world's theme is set when deploying")
	ErrNoTheme   = errors.New("this map has no theme")
)

// Coord is a cell position on one map.
type Coord struct{ X, Y int }

// Option is one thing the model proposed for a cell.
type Option struct {
	Name   string `json:"name"`
	Emoji  string `json:"emoji"`
	Color  string `json:"color"`
	Weight int    `json:"weight"`
}

// Cell is a generated cell.
type Cell struct {
	Name  string    `json:"name"`
	Emoji string    `json:"emoji"`
	Color string    `json:"color"`
	Alts  []Option  `json:"alts,omitempty"`
	By    string    `json:"by,omitempty"`
	At    time.Time `json:"at"`
}

// Placed is a cell with its position, for listings.
type Placed struct {
	X     int    `json:"x"`
	Y     int    `json:"y"`
	Name  string `json:"name"`
	Emoji string `json:"emoji"`
	Color string `json:"color"`
}

type gameMap struct {
	theme, themeBy string
	cells          map[Coord]*Cell
}

// World is the whole game state.
type World struct {
	Theme    string // the world's theme, set when deploying
	MaxCells int

	mu sync.RWMutex
	// saveMu serializes Save from capture to rename, so a save that read
	// older state can't land on disk after one that read newer state.
	saveMu sync.Mutex
	maps   map[string]*gameMap
	count  int
	rev    uint64 // bumped on every change (snapshots)
}

// New returns an empty world.
func New(theme string, maxCells int) *World {
	return &World{Theme: theme, MaxCells: maxCells, maps: map[string]*gameMap{}}
}

// Path is a parsed map path.
type Path struct {
	Parts []Coord // the cell opened at each level, from the world down
}

// String is the canonical form of the path.
func (p Path) String() string {
	s := make([]string, len(p.Parts))
	for i, c := range p.Parts {
		s[i] = fmt.Sprintf("%d,%d", c.X, c.Y)
	}
	return strings.Join(s, "/")
}

// Depth is 0 for the world.
func (p Path) Depth() int { return len(p.Parts) }

// Parent returns the path of the map that holds the cell this map is in,
// and that cell.
func (p Path) Parent() (Path, Coord) {
	n := len(p.Parts)
	return Path{Parts: p.Parts[:n-1]}, p.Parts[n-1]
}

// Child is the inner map of cell c on this map.
func (p Path) Child(c Coord) Path {
	parts := append(append([]Coord{}, p.Parts...), c)
	return Path{Parts: parts}
}

// ParsePath checks and parses a path string.
func ParsePath(s string) (Path, error) {
	if s == "" {
		return Path{}, nil
	}
	raw := strings.Split(s, "/")
	if len(raw) > MaxDepth {
		return Path{}, ErrMaxDepth
	}
	p := Path{}
	for i, part := range raw {
		xs, ys, ok := strings.Cut(part, ",")
		if !ok {
			return Path{}, ErrBadPath
		}
		x, err1 := strconv.Atoi(xs)
		y, err2 := strconv.Atoi(ys)
		if err1 != nil || err2 != nil {
			return Path{}, ErrBadPath
		}
		c := Coord{x, y}
		// Level i holds a cell of map i, which is the world for i == 0.
		if err := checkCoord(Path{Parts: p.Parts[:i]}, c); err != nil {
			return Path{}, err
		}
		p.Parts = append(p.Parts, c)
	}
	return p, nil
}

func checkCoord(p Path, c Coord) error {
	if p.Depth() == 0 {
		if abs(c.X) > WorldLimit || abs(c.Y) > WorldLimit {
			return ErrBadCoord
		}
		return nil
	}
	if c.X < 0 || c.Y < 0 || c.X >= InnerSize || c.Y >= InnerSize {
		return ErrBadCoord
	}
	return nil
}

// CheckCell says whether c is a valid cell of map p.
func CheckCell(p Path, c Coord) error { return checkCoord(p, c) }

// Bounds returns the fixed rectangle of an inner map; ok is false for the
// unbounded world.
func Bounds(p Path) (x, y, w, h int, ok bool) {
	if p.Depth() == 0 {
		return 0, 0, 0, 0, false
	}
	return 0, 0, InnerSize, InnerSize, true
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

// opened reports whether map p exists: the world always does; an inner
// map does once the cell above it is generated. Callers hold w.mu.
func (w *World) opened(p Path) bool {
	if p.Depth() == 0 {
		return true
	}
	parent, c := p.Parent()
	m := w.maps[parent.String()]
	return m != nil && m.cells[c] != nil && w.opened(parent)
}

// Opened reports whether map p can hold cells.
func (w *World) Opened(p Path) bool {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.opened(p)
}

// Get returns a copy of the cell, or nil.
func (w *World) Get(p Path, c Coord) *Cell {
	w.mu.RLock()
	defer w.mu.RUnlock()
	m := w.maps[p.String()]
	if m == nil || m.cells[c] == nil {
		return nil
	}
	cp := *m.cells[c]
	cp.Alts = append([]Option(nil), cp.Alts...)
	return &cp
}

// Set stores a newly generated cell.
func (w *World) Set(p Path, c Coord, cell Cell) error {
	if err := checkCoord(p, c); err != nil {
		return err
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.opened(p) {
		return ErrNoParent
	}
	if w.count >= w.MaxCells {
		return ErrFull
	}
	m := w.maps[p.String()]
	if m == nil {
		m = &gameMap{cells: map[Coord]*Cell{}}
		w.maps[p.String()] = m
	}
	if m.cells[c] != nil {
		return ErrExists
	}
	m.cells[c] = &cell
	w.count++
	w.rev++
	return nil
}

// Count is the number of generated cells.
func (w *World) Count() int {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.count
}

// MaxArea is the largest rectangle Rect returns, in cells.
const MaxArea = 64 * 64

// Rect lists the generated cells of map p inside the rectangle.
func (w *World) Rect(p Path, x, y, width, height int) ([]Placed, error) {
	if !rectOK(x, y, width, height) {
		return nil, ErrTooLarge
	}
	w.mu.RLock()
	defer w.mu.RUnlock()
	out := []Placed{}
	m := w.maps[p.String()]
	if m == nil {
		return out, nil
	}
	// Scan whichever is smaller: the rectangle or the map's cells.
	if len(m.cells) < width*height {
		for c, cell := range m.cells {
			if c.X >= x && c.X < x+width && c.Y >= y && c.Y < y+height {
				out = append(out, placed(c, cell))
			}
		}
		return out, nil
	}
	for yy := y; yy < y+height; yy++ {
		for xx := x; xx < x+width; xx++ {
			if cell := m.cells[Coord{xx, yy}]; cell != nil {
				out = append(out, placed(Coord{xx, yy}, cell))
			}
		}
	}
	return out, nil
}

// rectOK reports whether the rectangle is non-empty, at most MaxArea cells
// and has its far edges inside int. The values come from the caller's query,
// so nothing here may overflow: width*height is never computed unbounded,
// and x+width only once it's known to fit.
func rectOK(x, y, width, height int) bool {
	if width <= 0 || height <= 0 || width > MaxArea || height > MaxArea/width {
		return false
	}
	return x <= math.MaxInt-width && y <= math.MaxInt-height
}

func placed(c Coord, cell *Cell) Placed {
	return Placed{X: c.X, Y: c.Y, Name: cell.Name, Emoji: cell.Emoji, Color: cell.Color}
}

// MapTheme returns an inner map's theme and who set it.
func (w *World) MapTheme(p Path) (theme, by string) {
	w.mu.RLock()
	defer w.mu.RUnlock()
	if m := w.maps[p.String()]; m != nil {
		return m.theme, m.themeBy
	}
	return "", ""
}

// SetTheme sets an inner map's theme; the first one wins.
func (w *World) SetTheme(p Path, theme, by string) error {
	if p.Depth() == 0 {
		return ErrNoThemeOK
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.opened(p) {
		return ErrNoParent
	}
	m := w.maps[p.String()]
	if m == nil {
		m = &gameMap{cells: map[Coord]*Cell{}}
		w.maps[p.String()] = m
	}
	if m.theme != "" {
		return ErrThemeSet
	}
	m.theme, m.themeBy = theme, by
	w.rev++
	return nil
}

// Remove deletes cell c of map p and everything inside it: the inner maps
// below it, their themes and cells. It returns how
// many cells went. The cell can be generated again by the next click.
func (w *World) Remove(p Path, c Coord) (int, error) {
	if err := checkCoord(p, c); err != nil {
		return 0, err
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	m := w.maps[p.String()]
	if m == nil || m.cells[c] == nil {
		return 0, ErrNotInMap
	}
	delete(m.cells, c)
	removed := 1
	inside := p.Child(c).String()
	for key, sub := range w.maps {
		if key == inside || strings.HasPrefix(key, inside+"/") {
			removed += len(sub.cells)
			delete(w.maps, key)
		}
	}
	w.count -= removed
	w.rev++
	return removed, nil
}

// MapCells is how many cells map p has.
func (w *World) MapCells(p Path) int {
	w.mu.RLock()
	defer w.mu.RUnlock()
	if m := w.maps[p.String()]; m != nil {
		return len(m.cells)
	}
	return 0
}

// ClearTheme removes an inner map's theme, so the next visitor can set one.
// The world's theme stays a deploy setting.
func (w *World) ClearTheme(p Path) error {
	if p.Depth() == 0 {
		return ErrNoThemeOK
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	m := w.maps[p.String()]
	if m == nil || m.theme == "" {
		return ErrNoTheme
	}
	m.theme, m.themeBy = "", ""
	w.rev++
	return nil
}

// Ancestor is one level above a map: the cell that was opened, and the
// theme of the map that cell is on.
type Ancestor struct {
	Name, Emoji string
	MapTheme    string // the theme of the map holding this cell ("" for the world)
}

// Context is what the model needs to fill one cell.
type Context struct {
	WorldTheme string
	Ancestors  []Ancestor // from the world down to the cell that holds this map
	MapTheme   string     // this map's theme ("" for the world, or not set)
	Neighbours [3][3]*Placed
}

// ContextFor gathers the prompt context for cell c of map p.
func (w *World) ContextFor(p Path, c Coord) Context {
	w.mu.RLock()
	defer w.mu.RUnlock()
	ctx := Context{WorldTheme: w.Theme}
	for i := range p.Parts {
		holder := Path{Parts: p.Parts[:i]}
		hm := w.maps[holder.String()]
		a := Ancestor{}
		if hm != nil {
			a.MapTheme = hm.theme
			if cell := hm.cells[p.Parts[i]]; cell != nil {
				a.Name, a.Emoji = cell.Name, cell.Emoji
			}
		}
		ctx.Ancestors = append(ctx.Ancestors, a)
	}
	m := w.maps[p.String()]
	if m != nil {
		ctx.MapTheme = m.theme
		for dy := -1; dy <= 1; dy++ {
			for dx := -1; dx <= 1; dx++ {
				n := Coord{c.X + dx, c.Y + dy}
				if (dx != 0 || dy != 0) && m.cells[n] != nil {
					pl := placed(n, m.cells[n])
					ctx.Neighbours[dy+1][dx+1] = &pl
				}
			}
		}
	}
	return ctx
}
