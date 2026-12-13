import { watchAdminSnapshot } from "./adminSnapshot";
import "./style.css";
import L from "leaflet";
import {
  ADMIN_TOKEN_KEY,
  fetchCurrentGame,
  fetchLocatoonCells,
  fetchTrackers,
  setSessionKind,
  triggerShot,
} from "./api/client";
import { TrackerSocket, type ConnectionStatus } from "./api/socket";
import { SnapshotReconciler } from "./reconcile";
import { createMap } from "./map/map";
import { TrackerLayer } from "./map/trackerLayer";
import { DrawEngine } from "./map/engine";
import { cellBounds } from "./fogGrid";
import { PRESET_TEAMS, teamColor, teamName } from "./presetTeams";
import { textEl } from "./util/text";

setSessionKind("admin");

// Every tracker's exact position, unscoped by team -- admin/spectator only
// now that teams have asymmetric information (see /join, /team). Redirect
// straight to the login rather than letting fetchTrackers()/the WS feed
// fail with a 401 first.
const adminToken = localStorage.getItem(ADMIN_TOKEN_KEY);
if (!adminToken) {
  location.href = "/admin";
  throw new Error("admin session required");
}

const mapEl = document.querySelector<HTMLDivElement>("#map")!;
const statusEl = document.querySelector<HTMLSpanElement>("#status")!;
const hintEl = document.querySelector<HTMLParagraphElement>("#hint")!;
const defaultHint = hintEl.textContent ?? "";

const map = createMap(mapEl);
const trackers = new TrackerLayer(map);
const drawEngine = new DrawEngine(map);

// --- Locatoon claimed-territory overlay: shown only while locatoon is the
// active game mode (checked once via fetchCurrentGame below, same "not
// worth polling for" reasoning as board.ts's identical panel). Same
// cell-rectangle rendering as fog.ts/team.ts's locatoon view -- claimed
// cells are meant to be visible on this unscoped admin map too, not just
// the team-facing one.
const locatoonLegendEl = document.querySelector<HTMLDivElement>("#locatoon-legend")!;
const locatoonRenderer = L.canvas();
function locatoonCellStyle(ownerId: string): L.PathOptions {
  return { renderer: locatoonRenderer, color: teamColor(ownerId), weight: 1, fillColor: teamColor(ownerId), fillOpacity: 0.4 };
}
const locatoonCellRects = new Map<string, L.Rectangle>();
const locatoonCounts = new Map<string, number>();

function renderLocatoonLegend(): void {
  const total = [...locatoonCounts.values()].reduce((sum, n) => sum + n, 0);
  locatoonLegendEl.replaceChildren(
    ...Object.keys(PRESET_TEAMS).map((teamId) => {
      const count = locatoonCounts.get(teamId) ?? 0;
      const chip = document.createElement("span");
      chip.className = "locatoon-legend-chip";
      const dot = document.createElement("span");
      dot.className = "team-color-dot";
      dot.style.backgroundColor = teamColor(teamId);
      const label = document.createElement("span");
      label.textContent = `${teamName(teamId)} ${count}${total > 0 ? ` (${Math.round((count / total) * 100)}%)` : ""}`;
      chip.append(dot, label);
      return chip;
    }),
  );
}

function ensureLocatoonCellRect(row: number, col: number, ownerId: string): void {
  const key = `${row}_${col}`;
  if (locatoonCellRects.has(key)) return;
  const rect = L.rectangle(cellBounds(row, col), locatoonCellStyle(ownerId)).addTo(map).bindTooltip(textEl(`claimed by ${teamName(ownerId)}`));
  locatoonCellRects.set(key, rect);
  locatoonCounts.set(ownerId, (locatoonCounts.get(ownerId) ?? 0) + 1);
  renderLocatoonLegend();
}

function clearLocatoonCells(): void {
  for (const rect of locatoonCellRects.values()) rect.remove();
  locatoonCellRects.clear();
  locatoonCounts.clear();
  renderLocatoonLegend();
}

// Click a tracker's pin to make that tracker fire its own shot right now,
// over LoRa -- for on-demand range testing (see api/client.ts's
// triggerShot()), not part of normal gameplay. #hint briefly reports
// request success/failure; whether the shot actually reached anyone shows
// up separately, if at all, as a live "shot" event on whichever pin heard
// it.
let hintResetTimer: ReturnType<typeof setTimeout> | undefined;
function flashHint(text: string, durationMs = 3000): void {
  hintEl.textContent = text;
  clearTimeout(hintResetTimer);
  hintResetTimer = setTimeout(() => {
    hintEl.textContent = defaultHint;
  }, durationMs);
}
trackers.onPinClick((trackerId) => {
  flashHint(`Triggering a shot from ${trackerId}...`);
  triggerShot(trackerId)
    .then(() => flashHint(`Shot triggered from ${trackerId}.`))
    .catch((err) => {
      console.error("triggerShot failed:", err);
      flashHint(`Failed to trigger a shot from ${trackerId} (see console).`);
    });
});

// Test harness for the draw engine: clicking the map spawns a short-lived
// drawable, standing in for a powerup appearing until that system exists.
map.on("click", (e) => {
  drawEngine.spawn({
    id: crypto.randomUUID(),
    lat: e.latlng.lat,
    lon: e.latlng.lng,
    kind: "marker",
    icon: "⭐",
    label: "test drawable",
    ttlMs: 10_000,
  });
});


const socket = new TrackerSocket();
// The snapshot on load and after every reconnect, so trackers
// removed while the socket was down don't linger.
const reconciler = new SnapshotReconciler(trackers, fetchTrackers);
socket.onPosition((p) => reconciler.position(p));
socket.onRemoved((r) => reconciler.removed(r.trackerId));
socket.onShot((s) => trackers.applyShot(s.trackerId, { shooterId: s.shooterId, at: s.at }));
socket.onStatus((s) => setStatus(s));

watchAdminSnapshot(reconciler, socket, adminToken, () => trackers.fitOnce());
socket.connect(adminToken);

// The locatoon overlay/legend only means anything while locatoon is the
// active mode -- fetched once on load rather than polled, same "a mode
// switch mid-session is a rare admin action" reasoning as board.ts's
// identical panel.
fetchCurrentGame()
  .then((g) => {
    if (g.mode !== "locatoon") return;
    locatoonLegendEl.hidden = false;
    renderLocatoonLegend();
    fetchLocatoonCells()
      .then(({ cells }) => {
        for (const c of cells) ensureLocatoonCellRect(c.row, c.col, c.ownerId);
      })
      .catch((err) => console.error("initial locatoon cells fetch failed:", err));
    socket.onLocatoonCellDrawn((c) => ensureLocatoonCellRect(c.row, c.col, c.ownerId));
    socket.onLocatoonReset(() => clearLocatoonCells());
  })
  .catch((err) => console.error("fetchCurrentGame failed:", err));

// Keeps "shot by X · Ns ago" ticking over between actual events -- 5s is
// plenty responsive for a relative-time display and cheap enough to just
// run unconditionally.
setInterval(() => trackers.refreshLabels(), 5000);

function setStatus(s: ConnectionStatus): void {
  statusEl.textContent = s === "open" ? "live" : s;
  statusEl.className = `status status-${s}`;
}
