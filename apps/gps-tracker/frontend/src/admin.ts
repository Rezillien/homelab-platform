import "./style.css";
import QRCode from "qrcode";
import {
  ADMIN_TOKEN_KEY,
  adminLogin,
  assignTracker,
  autoAssignTrackers,
  createGame,
  endGame,
  fetchCurrentGame,
  fetchTrackers,
  resetLocatoon,
  resetTrackers,
  restartGame,
  setSessionKind,
  startGame,
  triggerBuzz,
  unassignTracker,
  updateGame,
  updateTeam,
} from "./api/client";
import type { Game, Team } from "./types";

// Mirrors internal/game/game.go's Role* constants.
const ROLES = [
  { value: "disabled", label: "Disabled" },
  { value: "seeker", label: "Seeker" },
  { value: "hider", label: "Hider" },
];

setSessionKind("admin");

const loginPanel = document.querySelector<HTMLDivElement>("#login-panel")!;
const loginForm = document.querySelector<HTMLFormElement>("#login-form")!;
const loginPassword = document.querySelector<HTMLInputElement>("#login-password")!;
const loginError = document.querySelector<HTMLParagraphElement>("#login-error")!;
const dashboard = document.querySelector<HTMLDivElement>("#dashboard")!;

const createPanel = document.querySelector<HTMLDivElement>("#create-panel")!;
const createForm = document.querySelector<HTMLFormElement>("#create-form")!;
const createName = document.querySelector<HTMLInputElement>("#create-name")!;
const createMode = document.querySelector<HTMLSelectElement>("#create-mode")!;
const createCooldown = document.querySelector<HTMLInputElement>("#create-cooldown")!;

const gamePanel = document.querySelector<HTMLDivElement>("#game-panel")!;
const gameNameEl = document.querySelector<HTMLSpanElement>("#game-name")!;
const gameModeEl = document.querySelector<HTMLSpanElement>("#game-mode")!;
const gameStatusEl = document.querySelector<HTMLSpanElement>("#game-status")!;
const startBtn = document.querySelector<HTMLButtonElement>("#start-game")!;
const endBtn = document.querySelector<HTMLButtonElement>("#end-game")!;
const restartBtn = document.querySelector<HTMLButtonElement>("#restart-game")!;
const editGameBtn = document.querySelector<HTMLButtonElement>("#edit-game")!;
const newGameBtn = document.querySelector<HTMLButtonElement>("#new-game")!;
const resetLocatoonBtn = document.querySelector<HTMLButtonElement>("#reset-locatoon")!;

const editForm = document.querySelector<HTMLFormElement>("#edit-form")!;
const editNameInput = document.querySelector<HTMLInputElement>("#edit-name")!;
const editModeSelect = document.querySelector<HTMLSelectElement>("#edit-mode")!;
const editCooldown = document.querySelector<HTMLInputElement>("#edit-cooldown")!;
const editCancelBtn = document.querySelector<HTMLButtonElement>("#edit-cancel")!;

// The power-cooldown input only means anything for locatoon mode -- shown
// next to whichever mode <select> it belongs to only when that select's
// current value is "locatoon".
function syncCooldownVisibility(modeSelect: HTMLSelectElement, cooldownInput: HTMLInputElement): void {
  cooldownInput.hidden = modeSelect.value !== "locatoon";
}
createMode.addEventListener("change", () => syncCooldownVisibility(createMode, createCooldown));
editModeSelect.addEventListener("change", () => syncCooldownVisibility(editModeSelect, editCooldown));

const teamListEl = document.querySelector<HTMLDivElement>("#team-list")!;

const autoAssignBtn = document.querySelector<HTMLButtonElement>("#auto-assign-btn")!;
const resetTrackersBtn = document.querySelector<HTMLButtonElement>("#reset-trackers-btn")!;
const trackerToolbarStatusEl = document.querySelector<HTMLSpanElement>("#tracker-toolbar-status")!;

const buzzListEl = document.querySelector<HTMLUListElement>("#buzz-list")!;
const buzzEmptyHintEl = document.querySelector<HTMLParagraphElement>("#buzz-empty-hint")!;

// Trackers currently reporting positions, refreshed by refreshBuzzList()
// below -- also drives the "assign a tracker" dropdown on each team card,
// so a tracker only shows up there once it's actually live.
let liveTrackerIds: string[] = [];

// The game last rendered by renderGame() -- the edit form pre-fills from
// this rather than re-fetching, since renderGame() already just ran.
let currentGame: Game | null = null;

function showLogin(message?: string): void {
  loginPanel.hidden = false;
  dashboard.hidden = true;
  if (message) {
    loginError.textContent = message;
    loginError.hidden = false;
  }
}

let buzzPollTimer: ReturnType<typeof setInterval> | undefined;
function showDashboard(): void {
  loginPanel.hidden = true;
  dashboard.hidden = false;
  if (!buzzPollTimer) {
    refreshBuzzList();
    buzzPollTimer = setInterval(refreshBuzzList, 5000);
  }
}

// sessionExpired stops the buzz poll (it would otherwise keep hitting the
// API with the dead token every 5s forever) and drops back to the login
// screen -- shared by every poller/handler that can hit a 401.
function sessionExpired(): void {
  clearInterval(buzzPollTimer);
  buzzPollTimer = undefined;
  localStorage.removeItem(ADMIN_TOKEN_KEY);
  showLogin("Session expired, log in again.");
}

// isAuthError reports whether err looks like a 401 from an expired/invalid
// admin session -- client.ts's fetch wrappers throw a plain Error with the
// status baked into the message rather than a typed error, so this is a
// pragmatic string check rather than something more structured.
function isAuthError(err: unknown): boolean {
  return String(err).includes("401");
}
function isNotFoundError(err: unknown): boolean {
  return String(err).includes("404");
}

loginForm.addEventListener("submit", (e) => {
  e.preventDefault();
  loginError.hidden = true;
  adminLogin(loginPassword.value)
    .then((token) => {
      localStorage.setItem(ADMIN_TOKEN_KEY, token);
      loginPassword.value = "";
      showDashboard();
      loadGame();
    })
    .catch((err) => {
      console.error("adminLogin failed:", err);
      loginError.textContent = "Wrong password.";
      loginError.hidden = false;
    });
});

createForm.addEventListener("submit", (e) => {
  e.preventDefault();
  createGame(createName.value, createMode.value, createCooldown.valueAsNumber || undefined)
    .then((g) => {
      createName.value = "";
      renderGame(g);
    })
    .catch((err) => console.error("createGame failed:", err));
});

startBtn.addEventListener("click", () => {
  startGame().then(loadGame).catch((err) => console.error("startGame failed:", err));
});
endBtn.addEventListener("click", () => {
  endGame().then(loadGame).catch((err) => console.error("endGame failed:", err));
});
restartBtn.addEventListener("click", () => {
  restartGame().then(loadGame).catch((err) => console.error("restartGame failed:", err));
});
newGameBtn.addEventListener("click", () => {
  createPanel.hidden = false;
  gamePanel.hidden = true;
  teamListEl.replaceChildren();
});

editGameBtn.addEventListener("click", () => {
  if (!currentGame) return;
  editNameInput.value = currentGame.name;
  editModeSelect.value = currentGame.mode;
  editCooldown.value = String(currentGame.powerCooldownSeconds);
  syncCooldownVisibility(editModeSelect, editCooldown);
  editForm.hidden = false;
});
editCancelBtn.addEventListener("click", () => {
  editForm.hidden = true;
});
editForm.addEventListener("submit", (e) => {
  e.preventDefault();
  updateGame(editNameInput.value, editModeSelect.value, editCooldown.valueAsNumber || undefined)
    .then((g) => {
      editForm.hidden = true;
      renderGame(g);
    })
    .catch((err) => {
      console.error("updateGame failed:", err);
      if (isAuthError(err)) {
        sessionExpired();
      }
    });
});

resetLocatoonBtn.addEventListener("click", () => {
  resetLocatoon().catch((err) => console.error("resetLocatoon failed:", err));
});

function loadGame(): void {
  fetchCurrentGame()
    .then(renderGame)
    .catch((err) => {
      if (isNotFoundError(err)) {
        currentGame = null;
        createPanel.hidden = false;
        gamePanel.hidden = true;
        return;
      }
      console.error("fetchCurrentGame failed:", err);
      if (isAuthError(err)) {
        sessionExpired();
      }
    });
}

function renderGame(g: Game): void {
  currentGame = g;
  createPanel.hidden = true;
  gamePanel.hidden = false;
  editForm.hidden = true;

  gameNameEl.textContent = g.name;
  gameModeEl.textContent = g.mode === "locatoon" ? `locatoon · ${g.powerCooldownSeconds}s power cooldown` : g.mode;
  gameStatusEl.textContent = g.status;
  startBtn.hidden = g.status !== "setup";
  endBtn.hidden = g.status !== "active";
  restartBtn.hidden = g.status === "setup";
  resetLocatoonBtn.hidden = g.mode !== "locatoon";

  teamListEl.replaceChildren(...g.teams.map((t) => renderTeamCard(g, t)));
}

function renderTeamCard(g: Game, team: Team): HTMLElement {
  const card = document.createElement("div");
  card.className = "team-card";

  const header = document.createElement("div");
  header.className = "team-card-header";
  const dot = document.createElement("span");
  dot.className = "team-color-dot";
  dot.style.backgroundColor = team.color;
  const heading = document.createElement("strong");
  heading.textContent = team.name;
  const roleSelect = document.createElement("select");
  roleSelect.className = "team-role-select";
  roleSelect.append(...ROLES.map((r) => new Option(r.label, r.value, false, r.value === team.role)));
  roleSelect.addEventListener("change", () => {
    updateTeam(team.id, roleSelect.value).then(loadGame).catch((err) => console.error("updateTeam failed:", err));
  });
  header.append(dot, heading, roleSelect);
  card.appendChild(header);

  const joinUrl = `${location.origin}/join?team=${encodeURIComponent(team.id)}`;
  const qrRow = document.createElement("div");
  qrRow.className = "team-qr-row";
  const qrCanvas = document.createElement("canvas");
  QRCode.toCanvas(qrCanvas, joinUrl, { width: 128, margin: 1 }).catch((err) => console.error("QR render failed:", err));
  const link = document.createElement("a");
  link.href = joinUrl;
  link.textContent = joinUrl;
  link.target = "_blank";
  link.rel = "noopener";
  link.className = "team-join-link";
  qrRow.append(qrCanvas, link);
  card.appendChild(qrRow);

  const trackerList = document.createElement("ul");
  trackerList.className = "team-tracker-list";
  for (const trackerId of team.trackerIds) {
    const li = document.createElement("li");
    const label = document.createElement("span");
    label.textContent = trackerId;
    const unassignBtn = document.createElement("button");
    unassignBtn.type = "button";
    unassignBtn.className = "secondary";
    unassignBtn.textContent = "×";
    unassignBtn.title = `Unassign ${trackerId}`;
    unassignBtn.addEventListener("click", () => {
      unassignTracker(team.id, trackerId).then(loadGame).catch((err) => console.error("unassignTracker failed:", err));
    });
    li.append(label, unassignBtn);
    trackerList.appendChild(li);
  }
  card.appendChild(trackerList);

  const assignRow = document.createElement("div");
  assignRow.className = "team-assign-row";
  const assigned = new Set(g.teams.flatMap((t) => t.trackerIds));
  const unassigned = liveTrackerIds.filter((id) => !assigned.has(id));
  const select = document.createElement("select");
  select.append(new Option("Assign a tracker…", "", true, true), ...unassigned.map((id) => new Option(id, id)));
  const assignBtn = document.createElement("button");
  assignBtn.type = "button";
  assignBtn.className = "secondary";
  assignBtn.textContent = "Assign";
  assignBtn.addEventListener("click", () => {
    if (!select.value) return;
    assignTracker(team.id, select.value).then(loadGame).catch((err) => console.error("assignTracker failed:", err));
  });
  assignRow.append(select, assignBtn);
  card.appendChild(assignRow);

  return card;
}

// flashTrackerToolbarStatus is the shared feedback for both tracker
// toolbar buttons -- same "brief text next to the button" shape as
// buzzRow's own status span below, cleared after a few seconds.
function flashTrackerToolbarStatus(text: string): void {
  trackerToolbarStatusEl.textContent = text;
  setTimeout(() => (trackerToolbarStatusEl.textContent = ""), 3000);
}

autoAssignBtn.addEventListener("click", () => {
  autoAssignBtn.disabled = true;
  autoAssignTrackers()
    .then(({ assigned }) => {
      flashTrackerToolbarStatus(assigned > 0 ? `assigned ${assigned} ✓` : "nothing to assign");
      if (assigned > 0) loadGame(); // refresh team cards to show the new assignments
    })
    .catch((err) => {
      console.error("autoAssignTrackers failed:", err);
      flashTrackerToolbarStatus("failed ✗");
      if (isAuthError(err)) {
        sessionExpired();
      }
    })
    .finally(() => {
      autoAssignBtn.disabled = false;
    });
});

// resetTrackersBtn forgets every tracker's last-known position -- e.g. to
// clear the fake trackers a preflight run leaves behind (see
// cmd/preflight) -- so it asks first: unlike auto-assign, this can't be
// undone by clicking it again, a removed tracker's pin is gone until that
// physical device reports in again.
resetTrackersBtn.addEventListener("click", () => {
  if (!confirm("Reset all trackers? Every tracker's last-known position (including real ones) is forgotten until it reports again.")) {
    return;
  }
  resetTrackersBtn.disabled = true;
  resetTrackers()
    .then(({ removed }) => {
      flashTrackerToolbarStatus(`removed ${removed} ✓`);
      refreshBuzzList();
    })
    .catch((err) => {
      console.error("resetTrackers failed:", err);
      flashTrackerToolbarStatus("failed ✗");
      if (isAuthError(err)) {
        sessionExpired();
      }
    })
    .finally(() => {
      resetTrackersBtn.disabled = false;
    });
});

function refreshBuzzList(): void {
  fetchTrackers()
    .then((positions) => {
      liveTrackerIds = positions.map((p) => p.trackerId);
      buzzEmptyHintEl.hidden = positions.length > 0;
      buzzListEl.replaceChildren(...positions.map(buzzRow));
    })
    .catch((err) => {
      console.error("fetchTrackers failed:", err);
      if (isAuthError(err)) {
        sessionExpired();
      }
    });
}

function buzzRow(p: { trackerId: string; label?: string }): HTMLLIElement {
  const li = document.createElement("li");
  li.className = "buzz-item";
  const label = document.createElement("span");
  label.textContent = p.label ? `${p.label} (${p.trackerId})` : p.trackerId;
  const button = document.createElement("button");
  button.type = "button";
  button.textContent = "🔊 Buzz";
  const status = document.createElement("span");
  status.className = "fire-status";
  button.addEventListener("click", () => {
    button.disabled = true;
    status.textContent = "buzzing…";
    triggerBuzz(p.trackerId)
      .then(() => (status.textContent = "sent ✓"))
      .catch((err) => {
        console.error("triggerBuzz failed:", err);
        status.textContent = "failed ✗";
      })
      .finally(() => {
        button.disabled = false;
        setTimeout(() => (status.textContent = ""), 3000);
      });
  });
  li.append(label, button, status);
  return li;
}

if (localStorage.getItem(ADMIN_TOKEN_KEY)) {
  showDashboard();
  loadGame();
} else {
  showLogin();
}
