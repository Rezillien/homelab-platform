import "./style.css";
import L from "leaflet";
import {
  ADMIN_TOKEN_KEY,
  fetchGridCells,
  fetchTrackers,
  resetGrid,
  setSessionKind,
  startDrawing,
  stopDrawing,
} from "./api/client";
import { TrackerSocket, type ConnectionStatus } from "./api/socket";
import { createMap } from "./map/map";
import { TrackerLayer } from "./map/trackerLayer";
import { cellBounds } from "./fogGrid";
import { teamColor, teamName } from "./presetTeams";
import { textEl } from "./util/text";

setSessionKind("admin");

// Admin/spectator only -- same reasoning as main.ts/board.ts's guard: this
// page shows and can toggle drawing mode for every tracker across every
// team, which teams themselves must not be able to do to each other. A
// team's own fog view/controls live at /team instead (scoped to its own
// tracker(s) by the backend).
const adminToken = localStorage.getItem(ADMIN_TOKEN_KEY);
if (!adminToken) {
  location.href = "/admin";
  throw new Error("admin session required");
}

// "Trap the path" game mode: a hider-role tracker's trail of movement
// claims grid cells (visible to everyone, colored by team) automatically
// as it goes; a non-hider tracker whose position later lands on a cell
// claimed by a different team springs a trap. Clicking a tracker's pin
// here still manually toggles its drawing flag (see toggleDrawing) as an
// admin-only override -- players can no longer do this themselves (see
// team.ts). The grid itself is unbounded --
// cells are identified purely by their own lat/lon (see fogGrid.ts), so
// there's nothing to set up or recenter for wherever the game is actually
// played; the server (internal/fog) only ever holds cells that were
// actually claimed, and this page only ever draws a rectangle for a cell
// it's told was claimed -- never a pre-filled board.

const mapEl = document.querySelector<HTMLDivElement>("#map")!;
const statusEl = document.querySelector<HTMLSpanElement>("#status")!;
const hintEl = document.querySelector<HTMLParagraphElement>("#hint")!;
const resetBtn = document.querySelector<HTMLButtonElement>("#reset-fog")!;
const countEl = document.querySelector<HTMLSpanElement>("#fog-count")!;
const defaultHint = hintEl.textContent ?? "";

const map = createMap(mapEl);
const trackers = new TrackerLayer(map);

// One shared canvas renderer instead of one SVG element per cell --
// noticeably cheaper once a game session has run long enough to claim a
// lot of cells.
const renderer = L.canvas();

// cellStyle/cellFlashStyle build a per-team style from ownerId (a team ID
// -- see fog.go's Apply doc) rather than one fixed color for every cell,
// so each team's claimed trail is visually distinguishable on the map.
function cellStyle(ownerId: string): L.PathOptions {
  return { renderer, color: teamColor(ownerId), weight: 1, fillColor: teamColor(ownerId), fillOpacity: 0.4 };
}
function cellFlashStyle(ownerId: string): L.PathOptions {
  return { ...cellStyle(ownerId), fillOpacity: 0.85 };
}

const cellRects = new Map<string, { rect: L.Rectangle; ownerId: string }>();
const drawing = new Set<string>();

function updateCount(): void {
  countEl.textContent = `${cellRects.size} cell${cellRects.size === 1 ? "" : "s"} claimed`;
}

let hintResetTimer: ReturnType<typeof setTimeout> | undefined;
function flashHint(text: string, durationMs = 4000): void {
  hintEl.textContent = text;
  clearTimeout(hintResetTimer);
  hintResetTimer = setTimeout(() => {
    hintEl.textContent = defaultHint;
  }, durationMs);
}

// Adds a rectangle for {row, col} if one doesn't already exist -- a no-op
// otherwise, so this is safe to call for both the initial fetchGridCells()
// load and every live "cell-drawn" event without duplicating rectangles.
function ensureCellRect(row: number, col: number, ownerId: string): void {
  const key = `${row}_${col}`;
  if (cellRects.has(key)) return;

  const rect = L.rectangle(cellBounds(row, col), cellStyle(ownerId))
    .addTo(map)
    .bindTooltip(textEl(`claimed by ${teamName(ownerId)}`));
  cellRects.set(key, { rect, ownerId });
  updateCount();
}

function flashCell(row: number, col: number): void {
  const entry = cellRects.get(`${row}_${col}`);
  if (!entry) return;
  entry.rect.setStyle(cellFlashStyle(entry.ownerId));
  setTimeout(() => entry.rect.setStyle(cellStyle(entry.ownerId)), 1000);
}

function clearAllCells(): void {
  for (const { rect } of cellRects.values()) rect.remove();
  cellRects.clear();
  updateCount();
}

async function toggleDrawing(trackerId: string): Promise<void> {
  const currentlyDrawing = drawing.has(trackerId);
  flashHint(`${currentlyDrawing ? "Stopping" : "Starting"} drawing for ${trackerId}...`);
  try {
    if (currentlyDrawing) {
      await stopDrawing(trackerId);
    } else {
      await startDrawing(trackerId);
    }
    // The "draw-mode" WS event this triggers (broadcast to every tab,
    // including this one) is what actually updates `drawing` and the pin
    // style -- see socket.onDrawMode below -- so there's nothing more to
    // do here on success.
  } catch (err) {
    console.error("toggleDrawing failed:", err);
    flashHint(`Failed to ${currentlyDrawing ? "stop" : "start"} drawing for ${trackerId} (see console).`);
  }
}

trackers.onPinClick((trackerId) => {
  toggleDrawing(trackerId).catch(() => {
    /* already reported inside toggleDrawing */
  });
});

resetBtn.addEventListener("click", () => {
  resetGrid().catch((err) => {
    console.error("resetGrid failed:", err);
    flashHint("Failed to reset the grid (see console).");
  });
});

fetchGridCells()
  .then(({ cells, drawers }) => {
    for (const c of cells) ensureCellRect(c.row, c.col, c.ownerId);
    for (const id of drawers) {
      drawing.add(id);
      trackers.setDrawing(id, true);
    }
  })
  .catch((err) => console.error("initial grid fetch failed:", err));

fetchTrackers()
  .then((positions) => {
    trackers.setAll(positions);
    for (const id of drawing) trackers.setDrawing(id, true);
  })
  .catch((err) => console.error("initial tracker fetch failed:", err));

const socket = new TrackerSocket();
socket.onPosition((p) => trackers.upsert(p));
socket.onRemoved((r) => trackers.remove(r.trackerId));
socket.onCellDrawn((c) => ensureCellRect(c.row, c.col, c.ownerId));
socket.onTrapped((t) => {
  flashHint(`🪤 ${t.trackerId} stepped into ${teamName(t.ownerId)}'s trap!`, 6000);
  navigator.vibrate?.(200);
  trackers.applyTrap(t.trackerId, { ownerId: t.ownerId, row: t.row, col: t.col, at: t.at });
  flashCell(t.row, t.col);
});
socket.onDrawMode((d) => {
  if (d.drawing) {
    drawing.add(d.trackerId);
  } else {
    drawing.delete(d.trackerId);
  }
  trackers.setDrawing(d.trackerId, d.drawing);
});
socket.onGridReset(() => clearAllCells());
socket.onStatus((s) => setStatus(s));
socket.connect(adminToken);

function setStatus(s: ConnectionStatus): void {
  statusEl.textContent = s === "open" ? "live" : s;
  statusEl.className = `status status-${s}`;
}
