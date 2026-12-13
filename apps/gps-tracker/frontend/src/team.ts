import "./style.css";
import L from "leaflet";
import {
  checkRange,
  claimLocatoonArea,
  fetchGameState,
  fetchHotCold,
  fetchLocatoonCells,
  fetchLocatoonState,
  fetchThermoState,
  fireLocatoonLaser,
  setSessionKind,
  startThermo,
  stopThermo,
  TEAM_TOKEN_KEY,
} from "./api/client";
import { TrackerSocket, type ConnectionStatus } from "./api/socket";
import { SnapshotReconciler, refreshOnReconnect } from "./reconcile";
import { createMap } from "./map/map";
import { TrackerLayer } from "./map/trackerLayer";
import { cellBounds } from "./fogGrid";
import { hotColdDisplay } from "./hotcold";
import { PRESET_TEAMS, teamColor, teamName } from "./presetTeams";
import { textEl } from "./util/text";

setSessionKind("team");

const token = localStorage.getItem(TEAM_TOKEN_KEY);
if (!token) {
  location.href = "/join";
  throw new Error("no team session");
}

const titleEl = document.querySelector<HTMLHeadingElement>("#team-title")!;
const statusEl = document.querySelector<HTMLSpanElement>("#status")!;
const boardBtnEl = document.querySelector<HTMLButtonElement>("#board-btn")!;
const modeRootEl = document.querySelector<HTMLDivElement>("#mode-root")!;

titleEl.textContent = `${localStorage.getItem("team_name") ?? "Team"} — ${localStorage.getItem("team_role") ?? ""}`;

function requireReauth(): void {
  localStorage.removeItem(TEAM_TOKEN_KEY);
  localStorage.removeItem("team_name");
  localStorage.removeItem("team_role");
  location.href = "/join";
}

function setStatus(s: ConnectionStatus): void {
  statusEl.textContent = s === "open" ? "live" : s;
  statusEl.className = `status status-${s}`;
}

fetchGameState()
  .then((state) => {
    if (state.mode === "fog") {
      mountFog(state.role);
    } else if (state.mode === "hotcold") {
      mountHotCold();
    } else if (state.mode === "thermo") {
      mountThermo(state.role);
    } else if (state.mode === "locatoon") {
      mountLocatoon(state.role);
    } else {
      modeRootEl.textContent = `Unknown game mode: ${state.mode}`;
    }
  })
  .catch((err) => {
    console.error("fetchGameState failed:", err);
    requireReauth();
  });

// hintForRole is the fog-mode explainer for what this team's role actually
// does -- there's no drawing toggle to click anymore (see mountFog), so
// this is the only place a player learns hiders draw automatically and
// seekers get trapped by any claimed cell.
function hintForRole(role: string): string {
  switch (role) {
    case "hider":
      return "You're a hider: your tracker draws its trail automatically as it moves.";
    case "seeker":
      return "You're a seeker: avoid stepping into a claimed cell, or you'll spring a trap.";
    default:
      return "Watching the board.";
  }
}

// ---- fog mode: same map + claimed-cell rendering as the old standalone
// fog.ts, scoped to this team's own tracker(s) -- the backend does the
// filtering (see hub.go's visible() and the requireTrackerAccess
// middleware), there's nothing extra to restrict here. Drawing itself is
// role-driven server-side now (see fog.Store.Apply's isHider param) --
// there's no click-to-toggle here anymore, unlike the admin/spectator fog
// page (fog.ts), which keeps a manual override.
function mountFog(role: string): void {
  modeRootEl.innerHTML = `<div id="map"></div><p id="hint">${hintForRole(role)}</p>`;
  const mapEl = modeRootEl.querySelector<HTMLDivElement>("#map")!;
  const hintEl = modeRootEl.querySelector<HTMLParagraphElement>("#hint")!;
  const defaultHint = hintEl.textContent ?? "";

  const map = createMap(mapEl);
  const trackers = new TrackerLayer(map);
  const renderer = L.canvas();
  function cellStyle(ownerId: string): L.PathOptions {
    return { renderer, color: teamColor(ownerId), weight: 1, fillColor: teamColor(ownerId), fillOpacity: 0.4 };
  }
  const cellRects = new Map<string, L.Rectangle>();

  let hintResetTimer: ReturnType<typeof setTimeout> | undefined;
  function flashHint(text: string, durationMs = 4000): void {
    hintEl.textContent = text;
    clearTimeout(hintResetTimer);
    hintResetTimer = setTimeout(() => {
      hintEl.textContent = defaultHint;
    }, durationMs);
  }

  function ensureCellRect(row: number, col: number, ownerId: string): void {
    const key = `${row}_${col}`;
    if (cellRects.has(key)) return;
    const rect = L.rectangle(cellBounds(row, col), cellStyle(ownerId))
      .addTo(map)
      .bindTooltip(textEl(`claimed by ${teamName(ownerId)}`));
    cellRects.set(key, rect);
  }

  const socket = new TrackerSocket();
  // The team's own snapshot on load and after every reconnect.
  const reconciler = new SnapshotReconciler(trackers, async () => (await fetchGameState()).trackers ?? []);
  socket.onPosition((p) => reconciler.position(p));
  socket.onRemoved((r) => reconciler.removed(r.trackerId));
  socket.onCellDrawn((c) => ensureCellRect(c.row, c.col, c.ownerId));
  socket.onTrapped((t) => {
    flashHint(`🪤 ${t.trackerId} stepped into ${teamName(t.ownerId)}'s trap!`, 6000);
    navigator.vibrate?.(200);
    trackers.applyTrap(t.trackerId, { ownerId: t.ownerId, row: t.row, col: t.col, at: t.at });
  });
  socket.onDrawMode((d) => trackers.setDrawing(d.trackerId, d.drawing));
  socket.onStatus(setStatus);
  refreshOnReconnect(
    reconciler,
    (cb) => socket.onStatus(cb),
    (err) => console.error("team snapshot failed:", err),
    () => trackers.fitOnce(),
  );
  socket.connect(token!);
  setInterval(() => trackers.refreshLabels(), 5000);
}

// ---- hot/cold mode: no map, no live socket -- only a distance-derived
// gauge polled over REST, so there's no raw position data on this page at
// all, even to inspect.
function mountHotCold(): void {
  statusEl.hidden = true; // polling-based; there's no persistent connection to report status for
  modeRootEl.innerHTML = `
    <div id="hotcold-panel">
      <div id="hotcold-signal" class="signal-bars">
        <span class="signal-bar"></span>
        <span class="signal-bar"></span>
        <span class="signal-bar"></span>
        <span class="signal-bar"></span>
        <span class="signal-bar"></span>
      </div>
      <div id="hotcold-label">—</div>
      <p id="hotcold-distance"></p>
    </div>
  `;
  const barEls = [...modeRootEl.querySelectorAll<HTMLSpanElement>(".signal-bar")];
  const labelEl = modeRootEl.querySelector<HTMLDivElement>("#hotcold-label")!;
  const distEl = modeRootEl.querySelector<HTMLParagraphElement>("#hotcold-distance")!;

  function setBars(count: number, color: string): void {
    barEls.forEach((bar, i) => {
      bar.classList.toggle("active", i < count);
      bar.style.backgroundColor = i < count ? color : "";
    });
  }

  function poll(): void {
    fetchHotCold()
      .then((hc) => {
        if (!hc.hasSignal) {
          setBars(0, "");
          labelEl.textContent = "No signal yet";
          labelEl.style.color = "";
          distEl.textContent = "Waiting for trackers to report in.";
          return;
        }
        const { label, color, bars } = hotColdDisplay(hc.distanceMeters ?? Infinity);
        setBars(bars, color);
        labelEl.textContent = label;
        labelEl.style.color = color;
        distEl.textContent =
          bars === 0
            ? "Move closer to pick up a signal."
            : `~${Math.round(hc.distanceMeters ?? 0)}m to the nearest opponent`;
      })
      .catch((err) => console.error("fetchHotCold failed:", err));
  }
  poll();
  setInterval(poll, 4000);
}

// formatClock renders whole seconds as MM:SS (H:MM:SS past an hour) --
// used only for the thermo-mode elapsed clock below.
function formatClock(totalSeconds: number): string {
  const s = Math.max(0, Math.floor(totalSeconds));
  const hh = Math.floor(s / 3600);
  const mm = Math.floor((s % 3600) / 60);
  const ss = s % 60;
  const pad = (n: number) => String(n).padStart(2, "0");
  return hh > 0 ? `${hh}:${pad(mm)}:${pad(ss)}` : `${mm}:${pad(ss)}`;
}

// ---- thermo mode: no map, no live socket -- same "polling-derived signal
// only" shape as hot/cold, but the signal here is two escalating-cost
// queries (range, thermometer) instead of one free-standing distance. The
// clock itself is server-side and global to the team (see thermo.Store.
// ElapsedSeconds): it starts at the team's first query, not at page load,
// and every member's device needs to show the same running value even
// though any one of them might be the one making queries. Each query
// response carries the authoritative elapsedSeconds and resyncs the
// display immediately, but a device that's just sitting there watching
// (not the one clicking) would otherwise never learn about a teammate's
// query on another device -- so a periodic poll (like hot/cold's) keeps
// it caught up too, with a local 1s tick only to fill the gap between
// polls/round-trips rather than being the source of truth.
//
// Seeker-only, like the backend routes it calls (see requireSeeker in
// game_handlers.go) -- thermo mode is strictly seeker-vs-hider, and can be
// a mixed composition (e.g. 3 seekers hunting 1 hider, or 1 seeker hunting
// 3 hiders), so a hider's own team never gets these buttons; it just sees
// a passive notice instead.
// PRESET_RANGES are the four one-tap radar distances -- meters, matching
// hotcold.ts's "Burning"/"Hot"/"Warm"/"Cold" band thresholds so the two
// distance-based modes read consistently to a player who's played both.
const PRESET_RANGES = [10, 30, 100, 300];

// thermoButton renders one of the six button cells: a label (the preset
// distance, "Custom", or the thermometer verb) plus an initially-empty
// result line that setOutcome fills in later. Every thermo action -- range
// check or thermometer stop -- reports its outcome this way: the pressed
// button's own color and this short line, nothing rendered elsewhere on
// the page (see mountThermo's doc for why).
function thermoButton(id: string, label: string, extraAttrs = ""): string {
  return `<button type="button" id="${id}" class="thermo-btn" ${extraAttrs}>
    <span class="thermo-btn-label">${label}</span>
    <span class="thermo-btn-result"></span>
  </button>`;
}

// ---- thermo mode: no map, no live socket -- same "polling-derived signal
// only" shape as hot/cold, but the signal here is two escalating-cost
// queries (range, thermometer) instead of one free-standing distance. The
// clock itself is server-side and global to the team (see thermo.Store.
// ElapsedSeconds): it starts at the team's first query, not at page load,
// and every member's device needs to show the same running value even
// though any one of them might be the one making queries. Each query
// response carries the authoritative elapsedSeconds and resyncs the
// display immediately, but a device that's just sitting there watching
// (not the one clicking) would otherwise never learn about a teammate's
// query on another device -- so a periodic poll (like hot/cold's) keeps
// it caught up too, with a local 1s tick only to fill the gap between
// polls/round-trips rather than being the source of truth.
//
// Six buttons total, no separate result text anywhere: four preset radar
// ranges, then a bottom row of a custom range and the thermometer
// start/stop toggle. Every button reports its own outcome by turning
// green/red (in-range/closer vs. out-of-range/further) with a short label
// on the button itself, rather than a sentence in a shared result area --
// faster to read at a glance mid-chase than prose.
//
// Seeker-only, like the backend routes it calls (see requireSeeker in
// game_handlers.go) -- thermo mode is strictly seeker-vs-hider, and can be
// a mixed composition (e.g. 3 seekers hunting 1 hider, or 1 seeker hunting
// 3 hiders), so a hider's own team never gets these buttons; it just sees
// a passive notice instead.
function mountThermo(role: string): void {
  statusEl.hidden = true;
  if (role !== "seeker") {
    modeRootEl.innerHTML = `<div id="thermo-panel"><p id="thermo-result">${
      role === "hider"
        ? "You're a hider: stay hidden. Seekers are actively searching for you with range and thermometer checks."
        : "Waiting for the operator to assign your role."
    }</p></div>`;
    return;
  }
  modeRootEl.innerHTML = `
    <div id="thermo-panel">
      <div id="thermo-clock">00:00</div>
      <input id="thermo-range-input" type="number" min="1" step="1" placeholder="Custom range (m)" />
      <div id="thermo-grid">
        ${PRESET_RANGES.map((m) => thermoButton(`thermo-preset-${m}`, `${m} m`, `data-range="${m}"`)).join("")}
        ${thermoButton("thermo-custom-btn", "Custom")}
        ${thermoButton("thermo-toggle-btn", "Start thermometer")}
      </div>
    </div>
  `;
  const clockEl = modeRootEl.querySelector<HTMLDivElement>("#thermo-clock")!;
  const rangeInput = modeRootEl.querySelector<HTMLInputElement>("#thermo-range-input")!;
  const presetBtns = [...modeRootEl.querySelectorAll<HTMLButtonElement>(".thermo-btn[data-range]")];
  const customBtn = modeRootEl.querySelector<HTMLButtonElement>("#thermo-custom-btn")!;
  const toggleBtn = modeRootEl.querySelector<HTMLButtonElement>("#thermo-toggle-btn")!;

  let displaySeconds = 0;
  let thermoActive = false;

  // resync adopts the server's authoritative elapsedSeconds (every query
  // response, and every poll, carries one) -- the local 1s-interval tick
  // below just fills the gaps in between.
  function resync(elapsedSeconds: number): void {
    displaySeconds = elapsedSeconds;
    clockEl.textContent = formatClock(displaySeconds);
  }
  setInterval(() => {
    displaySeconds += 1;
    clockEl.textContent = formatClock(displaySeconds);
  }, 1000);

  // setOutcome is the only feedback any thermo button ever gives: its own
  // color (green = in-range/closer, red = out-of-range/further) and a
  // short result line, replacing the previous prose-based approach.
  function setOutcome(btn: HTMLButtonElement, good: boolean, text: string): void {
    btn.classList.remove("in-range", "out-range");
    btn.classList.add(good ? "in-range" : "out-range");
    btn.querySelector(".thermo-btn-result")!.textContent = text;
  }

  function setBusy(btn: HTMLButtonElement, text: string): void {
    btn.querySelector(".thermo-btn-result")!.textContent = text;
  }

  function runRangeCheck(btn: HTMLButtonElement, rangeMeters: number): void {
    if (btn.disabled) return;
    btn.disabled = true;
    setBusy(btn, "…");
    checkRange(rangeMeters)
      .then((result) => {
        resync(result.elapsedSeconds);
        setOutcome(btn, result.inRange, result.inRange ? "In range" : "Out of range");
      })
      .catch((err) => {
        console.error("checkRange failed:", err);
        setBusy(btn, "Error");
      })
      .finally(() => {
        btn.disabled = false;
      });
  }

  presetBtns.forEach((btn) => {
    btn.addEventListener("click", () => runRangeCheck(btn, Number(btn.dataset.range)));
  });

  customBtn.addEventListener("click", () => {
    const rangeMeters = rangeInput.valueAsNumber;
    if (!rangeMeters || rangeMeters <= 0) {
      rangeInput.focus();
      return;
    }
    runRangeCheck(customBtn, rangeMeters);
  });
  rangeInput.addEventListener("keydown", (e) => {
    if (e.key === "Enter") customBtn.click();
  });

  function setToggleLabel(): void {
    toggleBtn.querySelector(".thermo-btn-label")!.textContent = thermoActive ? "Stop thermometer" : "Start thermometer";
    toggleBtn.classList.toggle("active", thermoActive);
  }

  function pollState(): void {
    fetchThermoState()
      .then((state) => {
        resync(state.elapsedSeconds);
        thermoActive = state.thermoActive;
        setToggleLabel();
      })
      .catch((err) => console.error("fetchThermoState failed:", err));
  }
  pollState();
  setInterval(pollState, 5000);

  toggleBtn.addEventListener("click", () => {
    toggleBtn.disabled = true;
    if (!thermoActive) {
      startThermo()
        .then((result) => {
          resync(result.elapsedSeconds);
          thermoActive = true;
          toggleBtn.classList.remove("in-range", "out-range");
          setBusy(toggleBtn, "Running…");
          setToggleLabel();
        })
        .catch((err) => {
          console.error("startThermo failed:", err);
          setBusy(toggleBtn, "Error");
        })
        .finally(() => {
          toggleBtn.disabled = false;
        });
    } else {
      stopThermo()
        .then((result) => {
          resync(result.elapsedSeconds);
          thermoActive = false;
          setToggleLabel();
          setOutcome(toggleBtn, result.closer, result.closer ? "Closer" : "Further");
        })
        .catch((err) => {
          console.error("stopThermo failed:", err);
          setBusy(toggleBtn, "Error");
        })
        .finally(() => {
          toggleBtn.disabled = false;
        });
    }
  });
}

// ---- locatoon mode: a Splatoon-style free-for-all territory game over the
// same grid fog mode uses -- every team's tracker(s) auto-claim the cell
// they're standing in as they move (rendered live via the
// "locatoon-cell-drawn" WS event below, same as fog's "cell-drawn"), plus
// two once-per-cooldown powers triggered from this page: an instant claim
// of everything within 20m, and a laser the player aims by tapping the
// map after arming it. The two powers share one cooldown (see
// locatoon.Store's doc) -- there's a single status line and both buttons
// disable together, not two independent timers.
//
// Every team plays simultaneously (no seeker/hider split, no traps), so
// unlike thermo mode this isn't gated to one role -- only RoleDisabled
// (a team explicitly sitting out the round) gets the passive notice below.
function mountLocatoon(role: string): void {
  if (role === "disabled") {
    modeRootEl.innerHTML = `<div id="locatoon-panel"><p id="locatoon-status-text">Your team is sitting out this round.</p></div>`;
    return;
  }
  modeRootEl.innerHTML = `
    <div id="locatoon-panel">
      <div id="locatoon-map-view">
        <div id="map"></div>
        <div id="locatoon-bar">
          <p id="locatoon-status-text">Powers ready</p>
          <div id="locatoon-buttons">
            <button type="button" id="locatoon-claim-btn" class="locatoon-btn">
              <span class="locatoon-btn-label">Claim 20m</span>
              <span class="locatoon-btn-result"></span>
            </button>
            <button type="button" id="locatoon-laser-btn" class="locatoon-btn">
              <span class="locatoon-btn-label">Laser</span>
              <span class="locatoon-btn-result"></span>
            </button>
          </div>
        </div>
      </div>
      <div id="locatoon-board-view" hidden>
        <h2>Territory claimed</h2>
        <ul id="locatoon-board-list"></ul>
      </div>
    </div>
  `;
  const mapViewEl = modeRootEl.querySelector<HTMLDivElement>("#locatoon-map-view")!;
  const boardViewEl = modeRootEl.querySelector<HTMLDivElement>("#locatoon-board-view")!;
  const boardListEl = modeRootEl.querySelector<HTMLUListElement>("#locatoon-board-list")!;
  const mapEl = modeRootEl.querySelector<HTMLDivElement>("#map")!;
  const statusTextEl = modeRootEl.querySelector<HTMLParagraphElement>("#locatoon-status-text")!;
  const claimBtn = modeRootEl.querySelector<HTMLButtonElement>("#locatoon-claim-btn")!;
  const laserBtn = modeRootEl.querySelector<HTMLButtonElement>("#locatoon-laser-btn")!;

  const map = createMap(mapEl);
  const trackers = new TrackerLayer(map);
  const renderer = L.canvas();
  function cellStyle(ownerId: string): L.PathOptions {
    return { renderer, color: teamColor(ownerId), weight: 1, fillColor: teamColor(ownerId), fillOpacity: 0.4 };
  }
  const cellRects = new Map<string, L.Rectangle>();
  // cellCounts tallies claimed cells per team -- kept in lockstep with
  // cellRects (see ensureCellRect/clearAllCells) rather than recomputed by
  // re-fetching, so the board view (see renderBoard) updates live from the
  // same "locatoon-cell-drawn" events the map already listens for.
  const cellCounts = new Map<string, number>();

  function ensureCellRect(row: number, col: number, ownerId: string): void {
    const key = `${row}_${col}`;
    if (cellRects.has(key)) return;
    const rect = L.rectangle(cellBounds(row, col), cellStyle(ownerId)).addTo(map).bindTooltip(textEl(`claimed by ${teamName(ownerId)}`));
    cellRects.set(key, rect);
    cellCounts.set(ownerId, (cellCounts.get(ownerId) ?? 0) + 1);
    if (!boardViewEl.hidden) renderBoard();
  }

  function clearAllCells(): void {
    for (const rect of cellRects.values()) rect.remove();
    cellRects.clear();
    cellCounts.clear();
    if (!boardViewEl.hidden) renderBoard();
  }

  // renderBoard lists every preset team (zero-claim ones included, so a
  // team that hasn't moved yet still shows up at 0) ranked by cells
  // claimed -- a live standings view, not a snapshot: it's called again
  // every time ensureCellRect/clearAllCells changes cellCounts while this
  // view is the one showing.
  function renderBoard(): void {
    const total = [...cellCounts.values()].reduce((sum, n) => sum + n, 0);
    const rows = Object.keys(PRESET_TEAMS)
      .map((id) => ({ id, count: cellCounts.get(id) ?? 0 }))
      .sort((a, b) => b.count - a.count);
    boardListEl.replaceChildren(
      ...rows.map(({ id, count }) => {
        const li = document.createElement("li");
        li.className = "locatoon-board-row";
        const dot = document.createElement("span");
        dot.className = "team-color-dot";
        dot.style.backgroundColor = teamColor(id);
        const name = document.createElement("span");
        name.className = "locatoon-board-name";
        name.textContent = teamName(id);
        const countEl = document.createElement("span");
        countEl.className = "locatoon-board-count";
        countEl.textContent = String(count);
        const pct = document.createElement("span");
        pct.className = "locatoon-board-pct";
        pct.textContent = total > 0 ? `${Math.round((count / total) * 100)}%` : "";
        li.append(dot, name, countEl, pct);
        return li;
      }),
    );
  }

  function showBoard(show: boolean): void {
    boardViewEl.hidden = !show;
    mapViewEl.hidden = show;
    boardBtnEl.textContent = show ? "Map" : "Board";
    if (show) renderBoard();
  }
  boardBtnEl.hidden = false;
  boardBtnEl.textContent = "Board";
  boardBtnEl.addEventListener("click", () => showBoard(!!boardViewEl.hidden));

  // ownPositions tracks this team's own tracker(s) -- the same ones
  // TrackerLayer is already drawing pins for -- purely so the laser aiming
  // line (aimLine below) has somewhere to start from. Never another
  // team's position: fetchGameState()/the WS feed only ever hand this page
  // its own team's trackers to begin with (see hub.go's visible()).
  const ownPositions = new Map<string, L.LatLng>();

  // --- power cooldown state, polled from the server (see pollState below)
  // -- both buttons share it, per locatoon.Store's shared-cooldown design.
  let powerReady = true;
  let remainingSeconds = 0;

  function renderStatus(): void {
    statusTextEl.textContent = powerReady ? "Powers ready" : `Powers ready in ${formatClock(remainingSeconds)}`;
    claimBtn.disabled = !powerReady;
    laserBtn.disabled = !powerReady;
    if (!powerReady) cancelAiming();
  }

  setInterval(() => {
    if (powerReady || remainingSeconds <= 0) return;
    remainingSeconds -= 1;
    if (remainingSeconds <= 0) powerReady = true;
    renderStatus();
  }, 1000);

  function pollState(): void {
    fetchLocatoonState()
      .then((state) => {
        powerReady = state.powerReady;
        remainingSeconds = state.powerRemainingSeconds;
        renderStatus();
      })
      .catch((err) => console.error("fetchLocatoonState failed:", err));
  }
  pollState();
  setInterval(pollState, 5000);

  // flashResult is the only feedback a power button ever gives -- its own
  // color and a short result line, same "button is the message" approach
  // as thermo mode's buttons, cleared after a few seconds so the button
  // goes back to its normal look once the moment's passed (unlike thermo's
  // buttons, which keep showing their last result indefinitely -- a
  // locatoon power is a burst of action mid-chase, not a standing reading
  // worth leaving on screen).
  function flashResult(btn: HTMLButtonElement, good: boolean, text: string): void {
    btn.classList.remove("in-range", "out-range");
    btn.classList.add(good ? "in-range" : "out-range");
    btn.querySelector(".locatoon-btn-result")!.textContent = text;
    setTimeout(() => {
      btn.classList.remove("in-range", "out-range");
      btn.querySelector(".locatoon-btn-result")!.textContent = "";
    }, 3000);
  }

  claimBtn.addEventListener("click", () => {
    if (claimBtn.disabled) return;
    cancelAiming();
    claimBtn.disabled = true;
    claimLocatoonArea()
      .then((result) => {
        flashResult(claimBtn, true, `+${result.claimed}`);
        powerReady = false;
        remainingSeconds = result.powerRemainingSeconds;
        renderStatus();
      })
      .catch((err) => {
        console.error("claimLocatoonArea failed:", err);
        flashResult(claimBtn, false, "Failed");
        renderStatus();
      });
  });

  // --- laser aiming: arming the button puts the map in "tap to aim" mode
  // (see the map click handler below) instead of firing immediately --
  // there's no separate confirm step, the map tap itself is the shot.
  let aiming = false;
  function setAiming(next: boolean): void {
    aiming = next;
    laserBtn.classList.toggle("active", aiming);
    laserBtn.querySelector(".locatoon-btn-label")!.textContent = aiming ? "Tap map to aim" : "Laser";
    mapEl.classList.toggle("locatoon-aiming", aiming);
  }
  function cancelAiming(): void {
    if (aiming) setAiming(false);
  }

  laserBtn.addEventListener("click", () => {
    if (laserBtn.disabled) return;
    setAiming(!aiming);
  });

  map.on("click", (e: L.LeafletMouseEvent) => {
    if (!aiming) return;
    setAiming(false);

    // Brief visual confirmation of the shot actually fired -- from
    // whichever of the team's own tracker positions the backend will pick
    // as the real origin (see locatoonTeamPosition's doc: first tracker
    // reporting, same order ownPositions was filled in), toward the
    // tapped point. A fixed "targeting" color rather than the team's own
    // (unknown client-side -- this page only ever learns its team's name
    // and role, not its ID, see join.ts), and dashed to read as a
    // reticle/beam rather than a claimed-cell outline. Purely cosmetic --
    // the claimed cells themselves render from the "locatoon-cell-drawn"
    // WS event, not from this line.
    const origin = ownPositions.values().next().value;
    if (origin) {
      const aimLine = L.polyline([origin, e.latlng], { color: "#ec4899", weight: 3, opacity: 0.9, dashArray: "6 6" }).addTo(map);
      setTimeout(() => aimLine.remove(), 1500);
    }

    laserBtn.disabled = true;
    fireLocatoonLaser(e.latlng.lat, e.latlng.lng)
      .then((result) => {
        flashResult(laserBtn, true, `+${result.claimed}`);
        powerReady = false;
        remainingSeconds = result.powerRemainingSeconds;
        renderStatus();
      })
      .catch((err) => {
        console.error("fireLocatoonLaser failed:", err);
        flashResult(laserBtn, false, "Failed");
        renderStatus();
      });
  });

  fetchLocatoonCells()
    .then(({ cells }) => {
      for (const c of cells) ensureCellRect(c.row, c.col, c.ownerId);
    })
    .catch((err) => console.error("initial locatoon cells fetch failed:", err));

  fetchGameState()
    .then((state) => {
      trackers.setAll(state.trackers);
      for (const p of state.trackers) ownPositions.set(p.trackerId, L.latLng(p.lat, p.lon));
    })
    .catch((err) => console.error("initial state fetch failed:", err));

  const socket = new TrackerSocket();
  socket.onPosition((p) => {
    trackers.upsert(p);
    ownPositions.set(p.trackerId, L.latLng(p.lat, p.lon));
  });
  socket.onRemoved((r) => {
    trackers.remove(r.trackerId);
    ownPositions.delete(r.trackerId);
  });
  socket.onLocatoonCellDrawn((c) => ensureCellRect(c.row, c.col, c.ownerId));
  socket.onLocatoonReset(() => clearAllCells());
  socket.onStatus(setStatus);
  socket.connect(token!);
}
