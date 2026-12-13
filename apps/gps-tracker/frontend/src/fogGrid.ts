import type L from "leaflet";

// Mirrors gps-tracker-server's internal/fog/fog.go exactly (same constant,
// same math) so a lat/lon hashes to the same cell on both sides -- no
// shared code between the Go server and this frontend anywhere in this
// repo (see e.g. tracker.Position vs types.ts's Position), so this is
// duplicated deliberately, not an oversight.
const CELL_METERS = 10;
const METERS_PER_DEGREE_LAT = 111_320; // ~constant everywhere, unlike longitude

function latStep(): number {
  return CELL_METERS / METERS_PER_DEGREE_LAT;
}

// Longitude compresses by cos(latitude) away from the equator, so this
// depends on which row (not one shared center) -- each row gets its own
// correction, evaluated at that row's own center latitude.
function lonStep(row: number): number {
  const rowCenterLat = (row + 0.5) * latStep();
  return latStep() / Math.cos((rowCenterLat * Math.PI) / 180);
}

export interface CellKey {
  row: number;
  col: number;
  key: string;
}

export function cellKey(lat: number, lon: number): CellKey {
  const row = Math.floor(lat / latStep());
  const col = Math.floor(lon / lonStep(row));
  return { row, col, key: `${row}_${col}` };
}

export function cellBounds(row: number, col: number): L.LatLngBoundsExpression {
  const south = row * latStep();
  const north = south + latStep();
  const step = lonStep(row);
  const west = col * step;
  const east = west + step;
  return [
    [south, west],
    [north, east],
  ];
}
