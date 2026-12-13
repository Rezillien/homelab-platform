// Package grid is the shared lat/lon-to-cell math behind every "claim
// squares of the map" game mode -- originally internal/fog's alone, now
// also used by internal/locatoon. Both modes need a lat/lon to hash to the
// same cell on the same physical ground, so the constants and formulas
// here have to be identical for whichever mode is active; factoring them
// out here instead of copy-pasting between the two Go packages (unlike the
// deliberate Go/TS duplication in fogGrid.ts, which exists because nothing
// is shared across that language boundary) is what actually guarantees
// that.
package grid

import (
	"fmt"
	"math"
)

// CellMeters is the approximate edge length of one grid cell, before
// longitude correction. Matches the frontend's identical constant in
// fogGrid.ts -- the two have to agree for a lat/lon to hash to the same
// cell key on both sides, but there's no shared code between the Go
// server and the TS frontend anywhere in this repo (see e.g.
// tracker.Position vs types.ts's Position), so that copy is duplicated
// deliberately, not an oversight.
const CellMeters = 10.0

// MetersPerDegreeLat is ~constant everywhere, unlike longitude.
const MetersPerDegreeLat = 111_320.0

// MaxGapMeters bounds how far apart two consecutive reports from the same
// tracker can be before InterpolatePath is worth calling at all -- callers
// compare a gap against this themselves (see fog.Store.Apply and
// locatoon.Store.Apply) and just treat the new report as a fresh,
// disconnected point past it. A real gap in coverage -- a dropped
// connection, a slow report interval -- covers at most a few dozen meters
// at walking pace; anything past this is far more likely a GPS glitch or
// the tracker having been physically picked up and moved, where claiming
// cells "through" the gap would claim ground nobody actually walked.
const MaxGapMeters = 300.0

// LatStep is the degrees-latitude edge length of a cell -- the same
// everywhere, unlike LonStep.
func LatStep() float64 { return CellMeters / MetersPerDegreeLat }

// LonStep returns the degrees-longitude edge length for cells in the given
// row. Longitude compresses by cos(latitude) away from the equator, so
// this depends on which row (not a single shared center) -- each row gets
// its own correction, evaluated at that row's own center latitude.
func LonStep(row int) float64 {
	rowCenterLat := (float64(row) + 0.5) * LatStep()
	return LatStep() / math.Cos(rowCenterLat*math.Pi/180)
}

// CellKey hashes a lat/lon to its containing cell's row/col and string key.
func CellKey(lat, lon float64) (row, col int, key string) {
	row = int(math.Floor(lat / LatStep()))
	col = int(math.Floor(lon / LonStep(row)))
	return row, col, fmt.Sprintf("%d_%d", row, col)
}

// CellCenter is CellKey's inverse: the lat/lon of the middle of the given
// cell. Used by any claim shaped by real-world distance from a point (see
// locatoon.Store.ClaimArea) rather than by which cells a path crosses.
func CellCenter(row, col int) (lat, lon float64) {
	lat = (float64(row) + 0.5) * LatStep()
	lon = (float64(col) + 0.5) * LonStep(row)
	return lat, lon
}

// PlanarDistanceMeters approximates the ground distance between two nearby
// points via an equirectangular projection (flat-plane, longitude scaled
// by cos(latitude)) rather than full haversine -- accurate enough at the
// tens-to-hundreds-of-meters scale this is ever used at (see
// MaxGapMeters), much cheaper, and consistent with the same approximation
// LonStep already makes for cell sizing.
func PlanarDistanceMeters(lat0, lon0, lat1, lon1 float64) float64 {
	dLatM := (lat1 - lat0) * MetersPerDegreeLat
	midLat := (lat0 + lat1) / 2
	dLonM := (lon1 - lon0) * MetersPerDegreeLat * math.Cos(midLat*math.Pi/180)
	return math.Hypot(dLatM, dLonM)
}

// CellCoord is one cell's row/col, with no owner/timestamp attached --
// what InterpolatePath returns, since a claimed CellEntry means something
// slightly different in each mode (fog.CellEntry vs locatoon.CellEntry).
type CellCoord struct{ Row, Col int }

// InterpolatePath returns every grid cell the straight line from
// (lat0,lon0) to (lat1,lon1) passes through, in order, via parametrized
// sampling -- not a true grid-traversal (e.g. Amanatides-Woo) since that's
// considerably more involved on this grid (column width varies by row, see
// LonStep), and isn't needed: gaps here span at most MaxGapMeters, a few
// cells across, so a few dozen oversampled points is cheap and, at 4x the
// per-axis cell resolution, can't hop over a cell corner undetected.
// Consecutive samples landing in the same cell are not deduplicated here
// -- callers that also need to dedupe against a tracker's last-known cell
// from a *previous* call do that themselves (see fog.Store.Apply and
// locatoon.Store.Apply).
func InterpolatePath(lat0, lon0, lat1, lon1 float64) []CellCoord {
	dLat := lat1 - lat0
	dLon := lon1 - lon0
	midRow := int(math.Floor(((lat0 + lat1) / 2) / LatStep()))
	midLonStep := LonStep(midRow)

	const oversample = 4.0
	stepsForLat := math.Abs(dLat) / LatStep() * oversample
	stepsForLon := math.Abs(dLon) / midLonStep * oversample
	n := int(math.Ceil(math.Max(stepsForLat, stepsForLon)))
	if n < 1 {
		n = 1
	}

	path := make([]CellCoord, 0, n+1)
	for i := 0; i <= n; i++ {
		t := float64(i) / float64(n)
		row, col, _ := CellKey(lat0+dLat*t, lon0+dLon*t)
		path = append(path, CellCoord{row, col})
	}
	return path
}
