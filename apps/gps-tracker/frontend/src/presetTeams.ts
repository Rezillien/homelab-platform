// Mirrors internal/game/game.go's presetTeams exactly (same IDs, names,
// colors) -- no shared code between the Go server and this frontend
// anywhere in this repo (see e.g. fogGrid.ts's CELL_METERS), so this is
// duplicated deliberately, not an oversight. Used to resolve a claimed fog
// cell's ownerId (a team ID -- see fog.go's Apply doc) to a color/name
// without an extra roster fetch, since the four teams are fixed and known
// ahead of time.
export interface PresetTeam {
  name: string;
  color: string;
}

export const PRESET_TEAMS: Record<string, PresetTeam> = {
  czerwony: { name: "Czerwony", color: "#dc2626" },
  zielony: { name: "Zielony", color: "#16a34a" },
  niebieski: { name: "Niebieski", color: "#2563eb" },
  zolty: { name: "Żółty", color: "#eab308" },
};

const FALLBACK_COLOR = "#6b6375";

// teamColor returns ownerId's team color, or a neutral gray for an
// ownerId that isn't one of the four preset teams (shouldn't normally
// happen, but cells claimed before a role change or in test data
// shouldn't render as invisible/broken).
export function teamColor(ownerId: string): string {
  return PRESET_TEAMS[ownerId]?.color ?? FALLBACK_COLOR;
}

// teamName returns ownerId's display name, falling back to the raw ID.
export function teamName(ownerId: string): string {
  return PRESET_TEAMS[ownerId]?.name ?? ownerId;
}
