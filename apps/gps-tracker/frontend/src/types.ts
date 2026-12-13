// Mirrors internal/tracker.Position and api.WSMessage on the backend.

export interface ShotInfo {
  shooterId: string;
  at: string;
}

// TrapInfo records who last trapped a tracker (by drawing the fog-of-war
// cell it stepped into), where, and when.
export interface TrapInfo {
  ownerId: string;
  row: number;
  col: number;
  at: string;
}

export interface Position {
  trackerId: string;
  label?: string;
  lat: number;
  lon: number;
  alt?: number;
  speed?: number;
  heading?: number;
  timestamp: string;
  // Who last shot this tracker and when, if ever. Only ever set by the
  // backend (Store.SetShot()) -- a location update never carries this
  // itself, see TrackerLayer.upsert() for how it's preserved anyway.
  lastShot?: ShotInfo;
  // Who last trapped this tracker and when, if ever. Same reasoning and
  // preservation-across-updates behavior as lastShot above, backed by
  // Store.SetTrap().
  lastTrap?: TrapInfo;
}

export interface RemovedData {
  trackerId: string;
}

// ShotData is a live "someone got shot" event; trackerId is the victim,
// mirrors the backend's shotData WebSocket payload.
export interface ShotData {
  trackerId: string;
  shooterId: string;
  at: string;
}

// CellDrawnData is a live "a tracker claimed a fog-of-war cell" event,
// mirrors the backend's cellDrawnData WebSocket payload.
export interface CellDrawnData {
  row: number;
  col: number;
  ownerId: string;
  at: string;
}

// TrappedData is a live "a tracker stepped into someone else's claimed
// cell" event; trackerId is the victim, ownerId drew the cell -- mirrors
// the backend's trappedData WebSocket payload.
export interface TrappedData {
  trackerId: string;
  ownerId: string;
  row: number;
  col: number;
  at: string;
}

// DrawModeData is a live "a tracker started/stopped drawing" event,
// mirrors the backend's drawModeData WebSocket payload.
export interface DrawModeData {
  trackerId: string;
  drawing: boolean;
}

export type WSMessage =
  | { type: "position"; data: Position }
  | { type: "removed"; data: RemovedData }
  | { type: "shot"; data: ShotData }
  | { type: "cell-drawn"; data: CellDrawnData }
  | { type: "trapped"; data: TrappedData }
  | { type: "draw-mode"; data: DrawModeData }
  | { type: "grid-reset"; data: Record<string, never> }
  | { type: "locatoon-cell-drawn"; data: CellDrawnData }
  | { type: "locatoon-reset"; data: Record<string, never> };

// --- Games, teams, and sessions -- mirrors internal/game and the new
// handlers in internal/api/{admin,game}_handlers.go. ---

export interface Team {
  id: string;
  name: string;
  color: string;
  role: string;
  password: string;
  trackerIds: string[];
}

export interface Game {
  id: string;
  name: string;
  mode: string; // "fog" | "hotcold" | "thermo" | "locatoon"
  status: string; // "setup" | "active" | "ended"
  teams: Team[];
  // Only meaningful for mode "locatoon" (see internal/locatoon) -- always
  // present regardless of mode, defaulted server-side.
  powerCooldownSeconds: number;
  createdAt: string;
  startedAt?: string;
  endedAt?: string;
}

// JoinInfo is the public (no-password) preview shown on the join page
// before the visitor types anything -- mirrors joinInfoResponse.
export interface JoinInfo {
  gameName: string;
  teamName: string;
  color: string;
  role: string;
}

// JoinResult is what a successful join exchanges the team password for --
// mirrors joinResponse.
export interface JoinResult {
  token: string;
  teamId: string;
  teamName: string;
  color: string;
  role: string;
  gameName: string;
  mode: string;
}

// GameState is the initial-load, team-scoped snapshot -- mirrors
// gameStateResponse. Trackers is only ever the caller's own team's.
export interface GameState {
  gameName: string;
  mode: string;
  status: string;
  teamName: string;
  color: string;
  role: string;
  trackers: Position[];
}

// HotCold is the caller's team's distance to its nearest opposing-team
// tracker -- mirrors hotColdResponse. Never carries the opponent's actual
// coordinates, only the derived distance.
export interface HotCold {
  hasSignal: boolean;
  distanceMeters?: number;
}

// --- Thermo mode: "range" (yes/no within a distance) and "thermometer"
// (closer/further between two points in time) -- mirrors the
// thermoStateResponse/rangeResponse/elapsedOnlyResponse/thermoStopResponse
// shapes in internal/api/game_handlers.go. Like HotCold, never carries an
// opponent's actual coordinates.

export interface ThermoState {
  elapsedSeconds: number;
  thermoActive: boolean;
}

export interface RangeResult {
  inRange: boolean;
  elapsedSeconds: number;
}

export interface ThermoElapsed {
  elapsedSeconds: number;
}

export interface ThermoStopResult {
  closer: boolean;
  elapsedSeconds: number;
}

// --- Locatoon mode: a Splatoon-style free-for-all territory game over the
// same grid fog mode uses -- mirrors internal/locatoon and
// locatoon_handlers.go.

// LocatoonCell is one claimed cell -- mirrors locatoon.CellEntry, same
// shape as a fog cell (see GridCellsResponse) but a separate type/store
// server-side.
export interface LocatoonCell {
  row: number;
  col: number;
  ownerId: string;
  at: string;
}

export interface LocatoonCellsResponse {
  cells: LocatoonCell[];
}

// LocatoonState is the caller's team's power-cooldown status -- mirrors
// locatoonStateResponse.
export interface LocatoonState {
  powerCooldownSeconds: number;
  powerReady: boolean;
  powerRemainingSeconds: number;
}

// LocatoonPowerResult is what claim-area/laser return -- mirrors
// locatoonPowerResponse.
export interface LocatoonPowerResult {
  claimed: number;
  powerRemainingSeconds: number;
}

// LocatoonTeamStatus is one team's locatoon standing -- claimed cells and
// last power use -- mirrors locatoon.TeamStatus. Admin-only (see
// GET /admin/locatoon/status): unlike LocatoonState above, this covers
// every team at once, not just the caller's own.
export interface LocatoonTeamStatus {
  teamId: string;
  claimedCells: number;
  lastPowerAt?: string;
  lastPowerKind?: string; // "area" | "laser", absent if never used
  powerReady: boolean;
  powerRemainingSeconds: number;
}
