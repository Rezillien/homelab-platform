// Maps a raw distance-to-nearest-opponent (see api/client.ts's
// fetchHotCold) to a signal-strength reading for team.ts's gauge: more bars
// the closer an opponent is, like a phone's signal indicator. Bands are
// chosen for on-foot party-game distances -- a few meters up to about a
// kilometer, beyond which there's nothing left to report -- not
// configurable per game; revisit if a second distance-based mode needs
// different thresholds.
export interface HotColdDisplay {
  label: string;
  color: string;
  bars: number; // 0-5: 0 is out of range, 5 is right on top of them
}

const BANDS: { maxMeters: number; label: string; color: string; bars: number }[] = [
  { maxMeters: 10, label: "Burning", color: "#dc2626", bars: 5 },
  { maxMeters: 30, label: "Hot", color: "#ea580c", bars: 4 },
  { maxMeters: 100, label: "Warm", color: "#d97706", bars: 3 },
  { maxMeters: 300, label: "Cold", color: "#2563eb", bars: 2 },
  { maxMeters: 1000, label: "Freezing", color: "#1e3a8a", bars: 1 },
];

const OUT_OF_RANGE: HotColdDisplay = { label: "Out of range", color: "", bars: 0 };

export function hotColdDisplay(distanceMeters: number): HotColdDisplay {
  for (const band of BANDS) {
    if (distanceMeters <= band.maxMeters) return band;
  }
  return OUT_OF_RANGE;
}
