import type {
  Game,
  GameState,
  HotCold,
  JoinResult,
  LocatoonCellsResponse,
  LocatoonPowerResult,
  LocatoonState,
  LocatoonTeamStatus,
  Position,
  RangeResult,
  Team,
  ThermoElapsed,
  ThermoState,
  ThermoStopResult,
} from "../types";

const BASE = "/api/v1";

// Exported so every page reads/writes the same localStorage keys instead of
// duplicating the string literals.
export const ADMIN_TOKEN_KEY = "admin_token";
export const TEAM_TOKEN_KEY = "team_token";

// Which kind of session this page acts as -- set once at startup by each
// entry point (see setSessionKind), not guessed from whatever's in storage.
// An operator who is *also* playing (both /admin and /join'd on the same
// browser) has both tokens in localStorage at once; without this, a single
// shared "prefer whichever token exists" heuristic would pick one kind for
// every request regardless of which page made it, so the admin dashboard's
// own API calls could get sent with the team token (or vice versa) and
// fail with 401 even though the right token was sitting right there.
type SessionKind = "admin" | "team";
let sessionKind: SessionKind = "admin";

// Call once at the top of each page's entry script to declare which kind of
// session it is -- admin.ts/main.ts/board.ts/fog.ts pass "admin", join.ts/
// team.ts pass "team".
export function setSessionKind(kind: SessionKind): void {
  sessionKind = kind;
}

// authHeader attaches this page's own session token first (per
// setSessionKind), falling back to the other kind only if that one isn't
// actually present -- e.g. a stray call made before setSessionKind runs.
function authHeader(): Record<string, string> {
  const [primaryKey, fallbackKey] =
    sessionKind === "team" ? [TEAM_TOKEN_KEY, ADMIN_TOKEN_KEY] : [ADMIN_TOKEN_KEY, TEAM_TOKEN_KEY];
  const token = localStorage.getItem(primaryKey) ?? localStorage.getItem(fallbackKey);
  return token ? { Authorization: `Bearer ${token}` } : {};
}

// ApiError is what every wrapper below throws for a non-2xx reply, so
// callers can branch on the HTTP status instead of parsing the message. The
// message keeps the old "<what> failed: <status>" wording. A network failure
// (server unreachable, DNS, CORS) is not an ApiError: fetch() rejects with
// its own TypeError before there is any status.
export class ApiError extends Error {
  readonly status: number;

  constructor(message: string, status: number) {
    super(message);
    this.name = "ApiError";
    this.status = status;
  }
}

// isUnauthorized reports whether err is a 401: the session token is missing,
// expired or invalid, and logging in again is the fix. Deliberately not 403
// (authenticated but not allowed: a new token wouldn't help) and not a
// network error (the session may well still be valid).
export function isUnauthorized(err: unknown): boolean {
  return err instanceof ApiError && err.status === 401;
}

async function getJSON<T>(path: string): Promise<T> {
  const res = await fetch(`${BASE}${path}`, { headers: authHeader() });
  if (!res.ok) {
    throw new ApiError(`GET ${path} failed: ${res.status}`, res.status);
  }
  return res.json();
}

async function postJSON<T>(path: string, body?: unknown): Promise<T> {
  const res = await fetch(`${BASE}${path}`, {
    method: "POST",
    headers: { "Content-Type": "application/json", ...authHeader() },
    body: body !== undefined ? JSON.stringify(body) : undefined,
  });
  if (!res.ok) {
    throw new ApiError(`POST ${path} failed: ${res.status}`, res.status);
  }
  // Most action endpoints (start/stop/trigger/reset/...) reply 202 Accepted
  // with no body at all, not 204 -- res.json() throws on an empty body
  // regardless of status, so check the body itself rather than assuming
  // only 204 is ever empty.
  const text = await res.text();
  return text ? (JSON.parse(text) as T) : (undefined as T);
}

// fetchTrackers returns every tracker's exact position -- admin/spectator
// only (see internal/api/router.go): a team session gets the same
// information scoped to its own trackers from fetchGameState() instead.
export async function fetchTrackers(): Promise<Position[]> {
  return getJSON<Position[]>("/trackers");
}

// Asks trackerId to fire its own shot right now, over LoRa -- for on-demand
// range testing, not part of normal gameplay. Fire-and-forget: resolving
// only means the server accepted and published the MQTT command, not that
// the tracker received it or that its LoRa broadcast reached anyone (there
// might be no other device in range, which is a valid test outcome, not an
// error). Whether it actually landed shows up later, if at all, as an
// ordinary "shot" WebSocket event on whichever tracker heard it.
export async function triggerShot(trackerId: string): Promise<void> {
  await postJSON(`/trackers/${encodeURIComponent(trackerId)}/trigger-shot`);
}

// Asks trackerId to sound its onboard buzzer right now -- for locating a
// tracker or getting its holder's attention, unrelated to gameplay. Same
// fire-and-forget shape as triggerShot: resolving only means the server
// accepted and published the MQTT command, not that the tracker received it
// or actually buzzed.
export async function triggerBuzz(trackerId: string): Promise<void> {
  await postJSON(`/trackers/${encodeURIComponent(trackerId)}/trigger-buzz`);
}

// GridCellsResponse is the body of GET /api/v1/grid/cells -- mirrors the
// backend's gridCellsResponse.
export interface GridCellsResponse {
  cells: { row: number; col: number; ownerId: string; at: string }[];
  drawers: string[];
}

// Fetches every currently-claimed fog-of-war cell and every tracker
// currently in drawing mode -- the initial-load counterpart to the live
// "cell-drawn"/"draw-mode" WebSocket events, same relationship as
// fetchTrackers() is to the "position" event.
export async function fetchGridCells(): Promise<GridCellsResponse> {
  return getJSON<GridCellsResponse>("/grid/cells");
}

// Clears every claimed fog-of-war cell -- a fresh board for a new round.
// Admin-only.
export async function resetGrid(): Promise<void> {
  await postJSON("/grid/reset");
}

// Puts trackerId into fog-of-war drawing mode -- its future position
// reports will claim whatever new cells it moves through. Requires an
// admin session, or a team session that owns trackerId.
export async function startDrawing(trackerId: string): Promise<void> {
  await postJSON(`/trackers/${encodeURIComponent(trackerId)}/draw/start`);
}

// Takes trackerId out of drawing mode. Cells it already claimed are
// unaffected.
export async function stopDrawing(trackerId: string): Promise<void> {
  await postJSON(`/trackers/${encodeURIComponent(trackerId)}/draw/stop`);
}

// --- Admin: login + game/team setup. ---

// adminLogin exchanges the operator password for a signed admin session
// token, storing it isn't this function's job -- callers persist the
// returned token themselves (see admin.ts).
export async function adminLogin(password: string): Promise<string> {
  const res = await fetch(`${BASE}/admin/login`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ password }),
  });
  if (!res.ok) {
    throw new ApiError(`adminLogin failed: ${res.status}`, res.status);
  }
  const data = await res.json();
  return data.token as string;
}

export async function fetchCurrentGame(): Promise<Game> {
  return getJSON<Game>("/admin/games/current");
}

// createGame replaces whatever game previously existed with a fresh one in
// "setup" status and no teams yet. powerCooldownSeconds only matters for
// mode "locatoon" (see internal/locatoon) -- omit it for every other mode.
export async function createGame(name: string, mode: string, powerCooldownSeconds?: number): Promise<Game> {
  return postJSON<Game>("/admin/games", { name, mode, powerCooldownSeconds });
}

export async function startGame(): Promise<void> {
  await postJSON("/admin/games/current/start");
}

export async function endGame(): Promise<void> {
  await postJSON("/admin/games/current/end");
}

// restartGame puts the current game back into "setup" (clearing its
// start/end timestamps) without touching its teams -- for rerunning the
// same session. Use createGame to wipe teams and start over instead.
export async function restartGame(): Promise<void> {
  await postJSON("/admin/games/current/restart");
}

// updateGame renames the current game, switches its mode, and/or changes
// its locatoon power cooldown in place, leaving its teams untouched. Same
// powerCooldownSeconds caveat as createGame.
export async function updateGame(name: string, mode: string, powerCooldownSeconds?: number): Promise<Game> {
  const res = await fetch(`${BASE}/admin/games/current`, {
    method: "PUT",
    headers: { "Content-Type": "application/json", ...authHeader() },
    body: JSON.stringify({ name, mode, powerCooldownSeconds }),
  });
  if (!res.ok) {
    throw new ApiError(`updateGame failed: ${res.status}`, res.status);
  }
  return res.json();
}

// updateTeam sets teamId's role -- the only editable field left on a
// preset team (see game.presetTeams; the roster itself is fixed, so
// there's no addTeam/removeTeam anymore).
export async function updateTeam(id: string, role: string): Promise<Team> {
  const res = await fetch(`${BASE}/admin/games/current/teams/${encodeURIComponent(id)}`, {
    method: "PUT",
    headers: { "Content-Type": "application/json", ...authHeader() },
    body: JSON.stringify({ role }),
  });
  if (!res.ok) {
    throw new ApiError(`updateTeam failed: ${res.status}`, res.status);
  }
  return res.json();
}

export async function assignTracker(teamId: string, trackerId: string): Promise<Team> {
  return postJSON<Team>(`/admin/games/current/teams/${encodeURIComponent(teamId)}/trackers`, { trackerId });
}

export async function unassignTracker(teamId: string, trackerId: string): Promise<void> {
  const res = await fetch(
    `${BASE}/admin/games/current/teams/${encodeURIComponent(teamId)}/trackers/${encodeURIComponent(trackerId)}`,
    { method: "DELETE", headers: authHeader() },
  );
  if (!res.ok) {
    throw new ApiError(`unassignTracker failed: ${res.status}`, res.status);
  }
}

// resetTrackers forgets every tracker's last-known position -- e.g. to
// clear the fake trackers a preflight run leaves behind before a real
// session starts. Team/game config is untouched, only live position state.
export async function resetTrackers(): Promise<{ removed: number }> {
  return postJSON<{ removed: number }>("/admin/trackers/reset");
}

// autoAssignTrackers bulk-applies every tracker's remembered device-side
// team hint to whichever of them still isn't on a team -- the on-demand
// counterpart to the automatic per-report assignment.
export async function autoAssignTrackers(): Promise<{ assigned: number }> {
  return postJSON<{ assigned: number }>("/admin/trackers/auto-assign");
}

// --- Public join flow + team-scoped gameplay reads. ---

export async function joinTeam(teamId: string, password: string): Promise<JoinResult> {
  const res = await fetch(`${BASE}/game/join`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ teamId, password }),
  });
  if (!res.ok) {
    throw new ApiError(`joinTeam failed: ${res.status}`, res.status);
  }
  return res.json();
}

export async function fetchGameState(): Promise<GameState> {
  return getJSON<GameState>("/game/state");
}

export async function fetchHotCold(): Promise<HotCold> {
  return getJSON<HotCold>("/game/hotcold");
}

export async function fetchThermoState(): Promise<ThermoState> {
  return getJSON<ThermoState>("/game/thermo/state");
}

export async function checkRange(rangeMeters: number): Promise<RangeResult> {
  return postJSON<RangeResult>("/game/thermo/range", { rangeMeters });
}

export async function startThermo(): Promise<ThermoElapsed> {
  return postJSON<ThermoElapsed>("/game/thermo/start");
}

export async function stopThermo(): Promise<ThermoStopResult> {
  return postJSON<ThermoStopResult>("/game/thermo/stop");
}

// fetchLocatoonCells returns every currently-claimed locatoon cell --
// visible to any logged-in participant, same as fetchGridCells.
export async function fetchLocatoonCells(): Promise<LocatoonCellsResponse> {
  return getJSON<LocatoonCellsResponse>("/locatoon/cells");
}

export async function resetLocatoon(): Promise<void> {
  await postJSON("/locatoon/reset");
}

export async function fetchLocatoonState(): Promise<LocatoonState> {
  return getJSON<LocatoonState>("/game/locatoon/state");
}

// claimLocatoonArea fires the "claim everything nearby" power around the
// team's current tracker position.
export async function claimLocatoonArea(): Promise<LocatoonPowerResult> {
  return postJSON<LocatoonPowerResult>("/game/locatoon/claim-area");
}

// fireLocatoonLaser fires the laser power, aimed at the point the player
// tapped on the map -- only its bearing from the team's current position
// matters, not its distance (see locatoon.Store.FireLaser's doc).
export async function fireLocatoonLaser(targetLat: number, targetLon: number): Promise<LocatoonPowerResult> {
  return postJSON<LocatoonPowerResult>("/game/locatoon/laser", { targetLat, targetLon });
}

// fetchLocatoonAdminStatus returns every team's claimed-cell count and
// last power use at once -- admin-only, for the admin map/board panels.
export async function fetchLocatoonAdminStatus(): Promise<LocatoonTeamStatus[]> {
  return getJSON<LocatoonTeamStatus[]>("/admin/locatoon/status");
}
