package world

import (
	"errors"
	"math"
	"testing"
)

func mustPath(t *testing.T, s string) Path {
	t.Helper()
	p, err := ParsePath(s)
	if err != nil {
		t.Fatalf("ParsePath(%q): %v", s, err)
	}
	return p
}

func TestParsePath(t *testing.T) {
	for _, s := range []string{"", "12,-3", "12,-3/4,7", "0,0/0,0/9,9/5,5"} {
		if got := mustPath(t, s).String(); got != s {
			t.Errorf("round trip %q -> %q", s, got)
		}
	}
	for s, want := range map[string]error{
		"1":                   ErrBadPath,
		"a,b":                 ErrBadPath,
		"1,2/10,0":            ErrBadCoord,
		"1,2/-1,0":            ErrBadCoord,
		"2000000000,0":        ErrBadCoord,
		"0,0/1,1/2,2/3,3/4,4": ErrMaxDepth,
	} {
		if _, err := ParsePath(s); !errors.Is(err, want) {
			t.Errorf("ParsePath(%q) = %v, want %v", s, err, want)
		}
	}
}

func cell(name string) Cell { return Cell{Name: name, Emoji: "x", Color: "stone"} }

func TestSetAndOpen(t *testing.T) {
	w := New("Medieval", 100)
	root := Path{}
	town := root.Child(Coord{12, -3})

	if err := w.Set(town, Coord{1, 1}, cell("Smithy")); !errors.Is(err, ErrNoParent) {
		t.Errorf("an unopened map must refuse cells: %v", err)
	}
	if err := w.SetTheme(town, "port", "ana"); !errors.Is(err, ErrNoParent) {
		t.Errorf("an unopened map must refuse a theme: %v", err)
	}
	if err := w.Set(root, Coord{12, -3}, cell("Oakford")); err != nil {
		t.Fatal(err)
	}
	if err := w.Set(root, Coord{12, -3}, cell("Again")); !errors.Is(err, ErrExists) {
		t.Errorf("second Set = %v", err)
	}
	if !w.Opened(town) {
		t.Fatal("the town should open once its cell exists")
	}
	if err := w.Set(town, Coord{10, 0}, cell("Out")); !errors.Is(err, ErrBadCoord) {
		t.Errorf("outside the 10×10: %v", err)
	}
	if err := w.Set(town, Coord{1, 1}, cell("Smithy")); err != nil {
		t.Fatal(err)
	}
	if err := w.SetTheme(town, "busy river port", "ana"); err != nil {
		t.Fatal(err)
	}
	if err := w.SetTheme(town, "ghost town", "bob"); !errors.Is(err, ErrThemeSet) {
		t.Errorf("second theme = %v", err)
	}
	if err := w.SetTheme(root, "x", ""); !errors.Is(err, ErrNoThemeOK) {
		t.Errorf("world theme = %v", err)
	}
	if th, by := w.MapTheme(town); th != "busy river port" || by != "ana" {
		t.Errorf("theme %q by %q", th, by)
	}
	if got := w.Get(town, Coord{1, 1}); got == nil || got.Name != "Smithy" {
		t.Errorf("Get = %v", got)
	}
	if w.Count() != 2 {
		t.Errorf("count %d", w.Count())
	}
}

func TestFull(t *testing.T) {
	w := New("x", 2)
	w.Set(Path{}, Coord{0, 0}, cell("a"))
	w.Set(Path{}, Coord{1, 0}, cell("b"))
	if err := w.Set(Path{}, Coord{2, 0}, cell("c")); !errors.Is(err, ErrFull) {
		t.Errorf("third cell = %v", err)
	}
}

func TestRect(t *testing.T) {
	w := New("x", 100)
	for _, c := range []Coord{{0, 0}, {5, 5}, {-3, 2}, {40, 40}} {
		w.Set(Path{}, c, cell("c"))
	}
	got, err := w.Rect(Path{}, -5, -5, 20, 20)
	if err != nil || len(got) != 3 {
		t.Errorf("Rect = %v, %v; want 3 cells", got, err)
	}
	// The big-rectangle branch (fewer cells than the area) gives the same.
	got, _ = w.Rect(Path{}, -5, -5, 60, 60)
	if len(got) != 4 {
		t.Errorf("Rect 60×60 = %d cells", len(got))
	}
	if _, err := w.Rect(Path{}, 0, 0, 100, 100); !errors.Is(err, ErrTooLarge) {
		t.Errorf("too large: %v", err)
	}
	if got, _ := w.Rect(Path{}.Child(Coord{9, 9}), 0, 0, 10, 10); len(got) != 0 {
		t.Errorf("an empty map has no cells: %v", got)
	}
}

func TestContextFor(t *testing.T) {
	w := New("Medieval", 100)
	w.Set(Path{}, Coord{0, 0}, Cell{Name: "Oakford", Emoji: "🏘️"})
	town := Path{}.Child(Coord{0, 0})
	w.SetTheme(town, "river port", "")
	w.Set(town, Coord{4, 4}, Cell{Name: "Dock", Emoji: "🛶"})
	w.Set(town, Coord{6, 6}, Cell{Name: "Far", Emoji: "x"})
	market := town.Child(Coord{4, 4})

	ctx := w.ContextFor(town, Coord{5, 5})
	if ctx.WorldTheme != "Medieval" || ctx.MapTheme != "river port" {
		t.Errorf("themes: %+v", ctx)
	}
	if len(ctx.Ancestors) != 1 || ctx.Ancestors[0].Name != "Oakford" {
		t.Errorf("ancestors: %+v", ctx.Ancestors)
	}
	if n := ctx.Neighbours[0][0]; n == nil || n.Name != "Dock" {
		t.Errorf("north-west neighbour: %+v", n)
	}
	if n := ctx.Neighbours[2][2]; n == nil || n.Name != "Far" {
		t.Errorf("south-east neighbour: %+v", n)
	}
	if ctx.Neighbours[1][1] != nil {
		t.Error("the centre is the cell itself")
	}

	deep := w.ContextFor(market, Coord{0, 0})
	if len(deep.Ancestors) != 2 || deep.Ancestors[1].Name != "Dock" || deep.Ancestors[1].MapTheme != "river port" {
		t.Errorf("deep ancestors: %+v", deep.Ancestors)
	}
}

func TestRectBoundsCannotOverflow(t *testing.T) {
	w := New("", 100)
	cases := []struct {
		name                string
		x, y, width, height int
		ok                  bool
	}{
		{"the largest square", 0, 0, 64, 64, true},
		{"one row of MaxArea", -5, 7, MaxArea, 1, true},
		{"one cell too many", 0, 0, MaxArea + 1, 1, false},
		{"area that wraps int", 0, 0, 1 << 32, 1 << 32, false},
		{"huge width, small height", 0, 0, math.MaxInt, 2, false},
		{"x+width past MaxInt", math.MaxInt - 10, 0, 64, 1, false},
		{"y+height past MaxInt", 0, math.MaxInt, 1, 1, false},
		{"far negative is fine", math.MinInt, math.MinInt, 64, 64, true},
		{"empty", 0, 0, 0, 5, false},
	}
	for _, c := range cases {
		_, err := w.Rect(Path{}, c.x, c.y, c.width, c.height)
		if (err == nil) != c.ok {
			t.Errorf("%s: err = %v, want ok=%v", c.name, err, c.ok)
		}
	}
}
