import { watchAdminSnapshot } from "./adminSnapshot";
import "./style.css";
import { ADMIN_TOKEN_KEY, fetchCurrentGame, fetchLocatoonAdminStatus, fetchTrackers, setSessionKind, triggerShot } from "./api/client";
import { TrackerSocket, type ConnectionStatus } from "./api/socket";
import { SnapshotReconciler } from "./reconcile";
import { TrackerState } from "./trackerState";
import { relativeTime } from "./util/time";
import { PRESET_TEAMS, teamColor, teamName } from "./presetTeams";
import type { LocatoonTeamStatus, Position } from "./types";

setSessionKind("admin");

// Admin/spectator only -- see main.ts's identical guard for why.
const adminToken = localStorage.getItem(ADMIN_TOKEN_KEY);
if (!adminToken) {
  location.href = "/admin";
  throw new Error("admin session required");
}

const statusEl = document.querySelector<HTMLSpanElement>("#status")!;
const tbody = document.querySelector<HTMLTableSectionElement>("#board-body")!;
const emptyHintEl = document.querySelector<HTMLParagraphElement>("#empty-hint")!;

const locatoonPanelEl = document.querySelector<HTMLElement>("#locatoon-admin-panel")!;
const locatoonBodyEl = document.querySelector<HTMLTableSectionElement>("#locatoon-admin-body")!;

// powerKindLabel turns a LocatoonTeamStatus.lastPowerKind ("area"/"laser")
// into what the team page's own buttons call them ("Claim 20m"/"Laser").
function powerKindLabel(kind: string): string {
  return kind === "area" ? "Claim 20m" : kind === "laser" ? "Laser" : kind;
}

// renderLocatoonPanel shows every preset team's claimed-cell count and
// last power use -- merges the roster with whatever AdminStatus actually
// returns (only teams with activity so far, see its doc), same "fill in
// the rest as zero/never" approach as team.ts's own board view. Rebuilt
// from scratch each call rather than diffed in place -- it's only ever 4
// rows, cheap enough that tracking per-row DOM nodes (like renderRow does
// for the much larger, individually-updating tracker table) isn't worth
// the complexity here.
function renderLocatoonPanel(statuses: LocatoonTeamStatus[]): void {
  const byTeam = new Map(statuses.map((s) => [s.teamId, s]));
  const totalClaimed = statuses.reduce((sum, s) => sum + s.claimedCells, 0);

  const rows = Object.keys(PRESET_TEAMS)
    .map((teamId) => ({
      teamId,
      status: byTeam.get(teamId),
    }))
    .sort((a, b) => (b.status?.claimedCells ?? 0) - (a.status?.claimedCells ?? 0));

  locatoonBodyEl.replaceChildren(
    ...rows.map(({ teamId, status }) => {
      const tr = document.createElement("tr");

      const teamCell = document.createElement("td");
      const teamCellInner = document.createElement("span");
      teamCellInner.className = "locatoon-admin-team-cell";
      const dot = document.createElement("span");
      dot.className = "team-color-dot";
      dot.style.backgroundColor = teamColor(teamId);
      const name = document.createElement("span");
      name.textContent = teamName(teamId);
      teamCellInner.append(dot, name);
      teamCell.appendChild(teamCellInner);

      const claimed = status?.claimedCells ?? 0;
      const claimedCell = document.createElement("td");
      claimedCell.textContent = String(claimed);

      const pctCell = document.createElement("td");
      pctCell.textContent = totalClaimed > 0 ? `${Math.round((claimed / totalClaimed) * 100)}%` : "—";

      const lastPowerCell = document.createElement("td");
      lastPowerCell.textContent =
        status?.lastPowerAt && status.lastPowerKind
          ? `${powerKindLabel(status.lastPowerKind)} · ${relativeTime(status.lastPowerAt)}`
          : "never";

      const cooldownCell = document.createElement("td");
      cooldownCell.textContent = !status || status.powerReady ? "ready" : `${status.powerRemainingSeconds}s`;

      tr.append(teamCell, claimedCell, pctCell, lastPowerCell, cooldownCell);
      return tr;
    }),
  );
}

// The locatoon panel only means anything while locatoon is the active
// mode -- fetched once on load rather than polled, since a mode switch
// mid-session is a rare admin action, not something this page needs to
// react to live.
fetchCurrentGame()
  .then((g) => {
    if (g.mode !== "locatoon") return;
    locatoonPanelEl.hidden = false;
    const poll = () => fetchLocatoonAdminStatus().then(renderLocatoonPanel).catch((err) => console.error("fetchLocatoonAdminStatus failed:", err));
    poll();
    setInterval(poll, 5000);
  })
  .catch((err) => console.error("fetchCurrentGame failed:", err));

interface Row {
  tr: HTMLTableRowElement;
  idCell: HTMLTableCellElement;
  posCell: HTMLTableCellElement;
  reportCell: HTMLTableCellElement;
  shotCell: HTMLTableCellElement;
  fireButton: HTMLButtonElement;
  fireStatus: HTMLSpanElement;
}

const state = new TrackerState();
const rows = new Map<string, Row>();

function updateEmptyHint(): void {
  emptyHintEl.hidden = rows.size > 0;
}

function renderRow(p: Position): void {
  let row = rows.get(p.trackerId);

  if (!row) {
    const tr = document.createElement("tr");
    const idCell = document.createElement("td");
    const posCell = document.createElement("td");
    const reportCell = document.createElement("td");
    const shotCell = document.createElement("td");
    const actionCell = document.createElement("td");

    const fireButton = document.createElement("button");
    fireButton.textContent = "🔫 Fire";
    const fireStatus = document.createElement("span");
    fireStatus.className = "fire-status";
    fireButton.addEventListener("click", () => fire(p.trackerId, fireButton, fireStatus));
    actionCell.append(fireButton, fireStatus);

    tr.append(idCell, posCell, reportCell, shotCell, actionCell);
    tbody.appendChild(tr);

    row = { tr, idCell, posCell, reportCell, shotCell, fireButton, fireStatus };
    rows.set(p.trackerId, row);
    updateEmptyHint();
  }

  row.idCell.textContent = p.label ? `${p.label} (${p.trackerId})` : p.trackerId;
  row.posCell.textContent = `${p.lat.toFixed(5)}, ${p.lon.toFixed(5)}`;
  row.reportCell.textContent = relativeTime(p.timestamp);
  row.shotCell.textContent = p.lastShot ? `by ${p.lastShot.shooterId} · ${relativeTime(p.lastShot.at)}` : "—";
}

function removeRow(trackerId: string): void {
  const row = rows.get(trackerId);
  if (!row) return;
  row.tr.remove();
  rows.delete(trackerId);
  state.remove(trackerId);
  updateEmptyHint();
}

async function fire(trackerId: string, button: HTMLButtonElement, statusEl: HTMLSpanElement): Promise<void> {
  button.disabled = true;
  statusEl.textContent = "firing…";
  try {
    await triggerShot(trackerId);
    statusEl.textContent = "sent ✓";
  } catch (err) {
    console.error("triggerShot failed:", err);
    statusEl.textContent = "failed ✗";
  } finally {
    button.disabled = false;
  }
  setTimeout(() => {
    statusEl.textContent = "";
  }, 3000);
}

const socket = new TrackerSocket();
// The snapshot on load and after every reconnect.
const reconciler = new SnapshotReconciler(
  {
    ids: () => rows.keys(),
    current: (id) => state.get(id),
    upsert: (p) => renderRow(state.upsert(p)),
    remove: (id) => removeRow(id),
  },
  fetchTrackers,
);
socket.onPosition((p) => reconciler.position(p));
socket.onRemoved((r) => reconciler.removed(r.trackerId));
socket.onShot((s) => {
  const merged = state.applyShot(s.trackerId, { shooterId: s.shooterId, at: s.at });
  if (merged) renderRow(merged);
});
socket.onStatus((s) => setStatus(s));
watchAdminSnapshot(reconciler, socket, adminToken);
socket.connect(adminToken);

// Keeps "Ns ago" columns ticking over between actual events, same interval
// as the map page's tooltip refresh (see main.ts).
setInterval(() => {
  for (const [, p] of state.entries()) renderRow(p);
}, 5000);

function setStatus(s: ConnectionStatus): void {
  statusEl.textContent = s === "open" ? "live" : s;
  statusEl.className = `status status-${s}`;
}
