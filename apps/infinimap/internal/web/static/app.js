"use strict";

// Infinimap's page: a canvas map of one level, live over SSE. Model output
// (names, emoji) only reaches the DOM through textContent, and the canvas
// through fillText.

const $ = (id) => document.getElementById(id);
const el = (tag, cls, text) => {
  const e = document.createElement(tag);
  if (cls) e.className = cls;
  if (text !== undefined) e.textContent = text;
  return e;
};

// ---- palette: the 16 names the model picks from ---------------------------

const PALETTE = {
  water: ["#6fa8dc", "#2f6aa3"], deep: ["#3b5b8f", "#1f3a63"], grass: ["#9bcf78", "#4f8a3a"],
  meadow: ["#ddd28a", "#8f8640"], forest: ["#4f8f5a", "#2a5a33"], sand: ["#ecd6a3", "#9c8653"],
  earth: ["#a8825e", "#6b5038"], stone: ["#b0afab", "#66666b"], snow: ["#f2f5f8", "#aab4be"],
  wood: ["#bf8a5e", "#7a5235"], brick: ["#cc735a", "#8a4431"], gold: ["#ecc04e", "#a8832a"],
  fire: ["#e8704a", "#b0432a"], royal: ["#9a72cc", "#614290"], shadow: ["#5a5468", "#2f2b38"],
  bone: ["#ebe4d2", "#a89f8a"],
};
const dark = matchMedia("(prefers-color-scheme: dark)");
const fill = (name) => (PALETTE[name] || PALETTE.stone)[dark.matches ? 1 : 0];
function inkOn(hex) {
  const n = parseInt(hex.slice(1), 16);
  const [r, g, b] = [(n >> 16) & 255, (n >> 8) & 255, n & 255];
  return 0.299 * r + 0.587 * g + 0.114 * b > 150 ? "#1f1d1a" : "#f7f5f0";
}

// ---- state ----------------------------------------------------------------

const S = {
  cfg: null,
  path: "",
  depth: 0,
  info: null, // the map: theme, trail, opened
  cells: new Map(), // "x,y" -> {x, y, name, emoji, color}
  pending: new Map(), // "x,y" -> position (0 = now)
  choosing: new Map(), // "x,y" -> true, for cells someone is choosing
  mine: new Set(), // "path|x,y" of cells this browser clicked and should choose
  offers: [], // this browser's open choices: {path, x, y, options, until}
  offerTimer: 0,
  cam: { x: 0.5, y: 0.5 }, // the cell at the centre of the screen
  px: 88, // cell size in CSS pixels
  hover: null,
  selected: null,
  es: null,
  loaded: null, // world rectangle already fetched
  fetchTimer: 0,
  anim: 0,
};

const canvas = $("map");
const ctx = canvas.getContext("2d");
let W = 0;
let H = 0;

const clientId = (() => {
  let id = localStorage.getItem("infinimap-client");
  if (!id) {
    id = (crypto.randomUUID ? crypto.randomUUID() : String(Math.random()).slice(2) + Date.now()).replace(/[^A-Za-z0-9-]/g, "");
    localStorage.setItem("infinimap-client", id);
  }
  return id;
})();

$("nick").value = localStorage.getItem("infinimap-nick") || "";
$("nick").addEventListener("change", () => localStorage.setItem("infinimap-nick", $("nick").value.trim()));

// ---- API ------------------------------------------------------------------

async function api(method, url, body) {
  const r = await fetch(url, {
    method,
    headers: { "Content-Type": "application/json", "X-Client-Id": clientId },
    body: body ? JSON.stringify(body) : undefined,
    cache: "no-store",
  });
  const data = await r.json().catch(() => ({}));
  // A 429 without a JSON body is the edge's rate limit, not the game's.
  const fallback = r.status === 429 ? "Too many clicks; wait a few seconds." : `HTTP ${r.status}`;
  if (!r.ok) throw Object.assign(new Error(data.error || fallback), { status: r.status, data });
  return data;
}

let toastTimer = 0;
function toast(msg) {
  const t = $("toast");
  t.textContent = msg;
  t.hidden = false;
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => (t.hidden = true), 3500);
}

// The map rests when the hour's GPU budget is spent: a banner counts down
// to the next free model call. Cells already pre-generated still work.
let restTimer = 0;
function rest(seconds) {
  const until = Date.now() + seconds * 1000;
  const b = $("resting");
  clearInterval(restTimer);
  const tick = () => {
    const left = Math.round((until - Date.now()) / 1000);
    if (left <= 0) {
      b.hidden = true;
      clearInterval(restTimer);
      return;
    }
    const m = Math.ceil(left / 60);
    $("resting-in").textContent = m > 1 ? `${m} min` : `${left} s`;
    b.hidden = false;
  };
  tick();
  restTimer = setInterval(tick, 1000);
}

// ---- geometry ---------------------------------------------------------------

const inner = () => S.depth > 0;
const size = () => S.cfg.inner_size;
const key = (x, y) => `${x},${y}`;

function layout() {
  if (inner()) {
    const n = size();
    S.px = Math.floor(Math.min((W - 24) / n, (H - 110) / n, 110));
    S.cam = { x: n / 2, y: n / 2 + 0.35 }; // a little up, clear of the hint box
  } else {
    S.px = W < 640 ? 72 : 88;
  }
}

function toCell(sx, sy) {
  return {
    x: Math.floor(S.cam.x + (sx - W / 2) / S.px),
    y: Math.floor(S.cam.y + (sy - H / 2) / S.px),
  };
}
function toScreen(x, y) {
  return { sx: W / 2 + (x - S.cam.x) * S.px, sy: H / 2 + (y - S.cam.y) * S.px };
}
function inBounds(c) {
  return !inner() || (c.x >= 0 && c.y >= 0 && c.x < size() && c.y < size());
}
function visible() {
  const a = toCell(0, 0);
  const b = toCell(W, H);
  return { x: a.x - 1, y: a.y - 1, w: b.x - a.x + 3, h: b.y - a.y + 3 };
}

// ---- drawing --------------------------------------------------------------

function draw(t = performance.now()) {
  ctx.setTransform(devicePixelRatio, 0, 0, devicePixelRatio, 0, 0);
  ctx.clearRect(0, 0, W, H);
  const v = visible();
  const gap = Math.max(2, Math.round(S.px * 0.04));
  const css = getComputedStyle(document.body);
  const line = css.getPropertyValue("--line").trim();
  const muted = css.getPropertyValue("--muted").trim();
  const accent = css.getPropertyValue("--accent").trim();

  for (let y = v.y; y < v.y + v.h; y++) {
    for (let x = v.x; x < v.x + v.w; x++) {
      if (!inBounds({ x, y })) continue;
      const { sx, sy } = toScreen(x, y);
      const c = S.cells.get(key(x, y));
      if (c) {
        drawCell(c, sx + gap / 2, sy + gap / 2, S.px - gap);
      } else {
        ctx.strokeStyle = line;
        ctx.lineWidth = 1;
        roundRect(sx + gap / 2 + 0.5, sy + gap / 2 + 0.5, S.px - gap - 1, S.px - gap - 1, 8);
        ctx.stroke();
      }
    }
  }

  // Cells in the queue: a spinner and the position.
  for (const [k, pos] of S.pending) {
    const [x, y] = k.split(",").map(Number);
    const { sx, sy } = toScreen(x, y);
    const cx = sx + S.px / 2;
    const cy = sy + S.px / 2;
    ctx.fillStyle = dark.matches ? "rgb(255 255 255 / .06)" : "rgb(0 0 0 / .05)";
    roundRect(sx + gap / 2, sy + gap / 2, S.px - gap, S.px - gap, 8);
    ctx.fill();
    ctx.strokeStyle = accent;
    ctx.lineWidth = 3;
    ctx.beginPath();
    const a = (t / 300) % (Math.PI * 2);
    ctx.arc(cx, cy - 6, S.px * 0.17, a, a + Math.PI * 1.3);
    ctx.stroke();
    ctx.fillStyle = muted;
    ctx.font = `600 ${Math.max(10, S.px * 0.13)}px ${css.fontFamily}`;
    ctx.textAlign = "center";
    ctx.textBaseline = "middle";
    ctx.fillText(pos === 0 ? "now" : `#${pos}`, cx, cy + S.px * 0.28);
  }

  // Cells being chosen: a dashed outline; "your pick" on this browser's.
  for (const k of S.choosing.keys()) {
    const [x, y] = k.split(",").map(Number);
    const { sx, sy } = toScreen(x, y);
    ctx.setLineDash([6, 4]);
    ctx.strokeStyle = accent;
    ctx.lineWidth = 2;
    roundRect(sx + gap / 2 + 1, sy + gap / 2 + 1, S.px - gap - 2, S.px - gap - 2, 8);
    ctx.stroke();
    ctx.setLineDash([]);
    ctx.fillStyle = muted;
    ctx.font = `600 ${Math.max(10, S.px * 0.13)}px ${css.fontFamily}`;
    ctx.textAlign = "center";
    ctx.textBaseline = "middle";
    const own = S.mine.has(`${S.path}|${k}`);
    ctx.fillText(own ? "your pick" : "choosing…", sx + S.px / 2, sy + S.px / 2);
  }

  for (const [c, color, width] of [[S.hover, muted, 1.5], [S.selected, accent, 3]]) {
    if (!c || !inBounds(c)) continue;
    const { sx, sy } = toScreen(c.x, c.y);
    ctx.strokeStyle = color;
    ctx.lineWidth = width;
    roundRect(sx + gap / 2, sy + gap / 2, S.px - gap, S.px - gap, 8);
    ctx.stroke();
  }

  anchorPopups();
  if (S.pending.size) S.anim = requestAnimationFrame(draw);
  else S.anim = 0;
}

// anchorPopups keeps the chooser and the cell panel next to their cell, so
// the pointer only has to move a little: to the right of the cell, or to the
// left when it doesn't fit, and kept inside the map. On a phone the panel
// goes above or below the cell instead, across the whole width.
function anchorPopups() {
  const o = S.offers[0];
  const ch = $("chooser");
  if (!ch.hidden && o) place(ch, o.path === S.path ? o : null);
  const p = $("panel");
  if (!p.hidden) place(p, S.selected);
}

function place(box, c) {
  const m = 8;
  if (!c) {
    box.classList.remove("anchored"); // not on this map: the corner, as before
    box.style.left = box.style.top = "";
    return;
  }
  box.classList.add("anchored");
  const { sx, sy } = toScreen(c.x, c.y);
  const w = box.offsetWidth;
  const h = box.offsetHeight;
  let left;
  let top;
  if (W < 640) {
    left = m;
    top = sy + S.px + m + h <= H - m ? sy + S.px + m : sy - h - m;
  } else {
    left = sx + S.px + m + w <= W - m ? sx + S.px + m : sx - w - m;
    top = sy + S.px / 2 - h / 2;
  }
  box.style.left = `${Math.round(Math.max(m, Math.min(left, W - w - m)))}px`;
  box.style.top = `${Math.round(Math.max(m, Math.min(top, H - h - m)))}px`;
}

function redraw() {
  if (!S.anim) S.anim = requestAnimationFrame(draw);
}

function drawCell(c, x, y, s) {
  const bg = fill(c.color);
  ctx.fillStyle = bg;
  roundRect(x, y, s, s, 8);
  ctx.fill();
  const font = getComputedStyle(document.body).fontFamily;
  ctx.textAlign = "center";
  ctx.textBaseline = "middle";
  ctx.font = `${Math.round(s * 0.36)}px ${font}`;
  ctx.fillText(c.emoji, x + s / 2, y + s * 0.36);
  ctx.fillStyle = inkOn(bg);
  const fs = Math.max(9, Math.round(s * 0.135));
  ctx.font = `600 ${fs}px ${font}`;
  const lines = wrap(c.name, s - 8);
  lines.forEach((l, i) => ctx.fillText(l, x + s / 2, y + s * 0.72 + (i - (lines.length - 1) / 2) * fs * 1.1));
}

// One or two lines that fit; a word too long for a line is cut with "…".
function wrap(text, max) {
  const fit = (s) => {
    if (ctx.measureText(s).width <= max) return s;
    while (s.length > 1 && ctx.measureText(s + "…").width > max) s = s.slice(0, -1);
    return s + "…";
  };
  if (ctx.measureText(text).width <= max) return [text];
  const words = text.split(" ");
  if (words.length === 1) return [fit(text)];
  return [fit(words[0]), fit(words.slice(1).join(" "))];
}

function roundRect(x, y, w, h, r) {
  ctx.beginPath();
  ctx.roundRect(x, y, w, h, r);
}

function resize() {
  const r = canvas.getBoundingClientRect();
  W = r.width;
  H = r.height;
  canvas.width = Math.round(W * devicePixelRatio);
  canvas.height = Math.round(H * devicePixelRatio);
  if (S.cfg) {
    const cam = S.cam;
    layout();
    if (!inner()) S.cam = cam;
    scheduleFetch();
    redraw();
  }
}
new ResizeObserver(resize).observe(canvas);
dark.addEventListener("change", redraw);

// ---- loading a map --------------------------------------------------------

function hashState() {
  const h = new URLSearchParams(location.hash.slice(1));
  return { path: h.get("p") || "", x: parseInt(h.get("x") ?? "0", 10) || 0, y: parseInt(h.get("y") ?? "0", 10) || 0 };
}

function setHash(replace) {
  const h = new URLSearchParams();
  if (S.path) h.set("p", S.path);
  else {
    h.set("x", Math.floor(S.cam.x));
    h.set("y", Math.floor(S.cam.y));
  }
  const url = "#" + h.toString();
  if (url === location.hash) return;
  if (replace) history.replaceState(null, "", url);
  else history.pushState(null, "", url);
}

async function enter(path, x = 0, y = 0) {
  S.path = path;
  S.depth = path ? path.split("/").length : 0;
  S.cells.clear();
  S.choosing.clear();
  S.pending.clear();
  S.loaded = null;
  S.selected = null;
  S.hover = null;
  $("panel").hidden = true;
  $("theme-ask").hidden = true;
  layout();
  if (!inner()) S.cam = { x: x + 0.5, y: y + 0.5 };
  $("goto").hidden = inner();
  listen();
  try {
    await load();
  } catch (e) {
    toast(e.message);
    if (path) return enter("");
  }
  renderTrail();
  if (S.cfg.region_themes && inner() && S.info.opened && !S.info.theme) askTheme();
  legend();
  redraw();
}

async function load() {
  let url = `api/map?path=${encodeURIComponent(S.path)}`;
  let rect = null;
  if (!inner()) {
    rect = visible();
    // Fetch a margin around the screen, within the server's area limit.
    const side = Math.floor(Math.sqrt(S.cfg.max_area));
    rect.x -= 4;
    rect.y -= 4;
    rect.w = Math.min(rect.w + 8, side);
    rect.h = Math.min(rect.h + 8, side);
    url += `&x=${rect.x}&y=${rect.y}&w=${rect.w}&h=${rect.h}`;
  }
  const m = await api("GET", url);
  if (m.path !== S.path) return; // moved on meanwhile
  S.info = m;
  if (!m.opened && inner()) throw new Error("That cell hasn't been discovered yet.");
  for (const c of m.cells) S.cells.set(key(c.x, c.y), c);
  setPending(m.queue);
  for (const c of m.choosing || []) {
    S.choosing.set(key(c.x, c.y), true);
    if (c.options) offer(S.path, c); // ours, e.g. after a reload
  }
  S.loaded = rect;
  $("world-theme").textContent = inner()
    ? m.theme ? `· ${m.theme}` : "· no theme yet"
    : `· ${S.cfg.world_theme}`;
  redraw();
}

function scheduleFetch() {
  if (inner() || !S.cfg) return;
  clearTimeout(S.fetchTimer);
  S.fetchTimer = setTimeout(() => {
    const v = visible();
    const l = S.loaded;
    if (!l || v.x < l.x || v.y < l.y || v.x + v.w > l.x + l.w || v.y + v.h > l.y + l.h) load().catch((e) => toast(e.message));
    setHash(true);
  }, 150);
}

function setPending(list) {
  S.pending.clear();
  for (const p of list) S.pending.set(key(p.x, p.y), p.pos);
  legend();
  redraw();
}

function listen() {
  if (S.es) S.es.close();
  const es = new EventSource(`api/events?path=${encodeURIComponent(S.path)}`);
  S.es = es;
  es.addEventListener("cell", (e) => {
    const d = JSON.parse(e.data);
    S.cells.set(key(d.x, d.y), { x: d.x, y: d.y, name: d.cell.name, emoji: d.cell.emoji, color: d.cell.color });
    S.pending.delete(key(d.x, d.y));
    S.choosing.delete(key(d.x, d.y));
    S.mine.delete(`${S.path}|${key(d.x, d.y)}`);
    dropOffer(S.path, d.x, d.y);
    if (S.selected && S.selected.x === d.x && S.selected.y === d.y) showCell(S.selected);
    redraw();
  });
  es.addEventListener("queue", (e) => setPending(JSON.parse(e.data)));
  es.addEventListener("choosing", (e) => {
    const d = JSON.parse(e.data);
    const k = key(d.x, d.y);
    S.pending.delete(k);
    S.choosing.set(k, true);
    if (S.mine.has(`${S.path}|${k}`)) offer(S.path, d);
    legend();
    redraw();
  });
  es.addEventListener("failed", (e) => {
    const d = JSON.parse(e.data);
    S.pending.delete(key(d.x, d.y));
    toast(`${d.x}:${d.y} — ${d.reason}`);
    redraw();
  });
  es.addEventListener("theme", (e) => {
    const d = JSON.parse(e.data);
    if (S.info) S.info.theme = d.theme;
    // An empty theme: an admin cleared it, so it can be set again.
    $("world-theme").textContent = d.theme ? `· ${d.theme}` : "";
    $("theme-ask").hidden = true;
  });
  // An admin removed a cell: it's free to be generated again.
  es.addEventListener("removed", (e) => {
    const d = JSON.parse(e.data);
    S.cells.delete(key(d.x, d.y));
    if (S.selected && S.selected.x === d.x && S.selected.y === d.y) showCell(S.selected);
    redraw();
  });
  // The cell holding this map was removed, so the map is gone: back to the world.
  es.addEventListener("reset", () => {
    toast("This area was cleared.");
    go("");
  });
  // After a reconnect the server sends the queue again; reload missed cells.
  es.addEventListener("open", () => {
    if (S.info) load().catch(() => {});
  });
}

// ---- trail, legend, panel, theme ------------------------------------------

function renderTrail() {
  const nav = $("trail");
  nav.replaceChildren();
  const crumb = (label, path, current) => {
    const b = el("button", "", label);
    b.type = "button";
    if (current) b.setAttribute("aria-current", "page");
    else b.addEventListener("click", () => go(path));
    nav.append(b);
  };
  crumb("🌍 World", "", !inner());
  for (const [i, t] of (S.info.trail || []).entries()) {
    nav.append(el("span", "sep", "›"));
    crumb(`${t.emoji || ""} ${t.name || `${t.x}:${t.y}`}`, t.path, i === S.info.trail.length - 1);
  }
}

function legend() {
  const parts = [];
  if (S.hover && inBounds(S.hover)) parts.push(`${S.hover.x}:${S.hover.y}`);
  if (S.pending.size) parts.push(`${S.pending.size} waiting here`);
  parts.push("click empty: discover · double-click: go inside" + (inner() ? " · Esc: up" : " · drag: move"));
  $("legend").textContent = parts.join(" · ");
}

async function showCell(c) {
  try {
    const d = await api("GET", `api/cell?path=${encodeURIComponent(S.path)}&x=${c.x}&y=${c.y}`);
    if (!S.selected || S.selected.x !== c.x || S.selected.y !== c.y) return;
    $("p-emoji").textContent = d.cell.emoji;
    $("p-name").textContent = d.cell.name;
    $("p-where").textContent = `${c.x}:${c.y}` + (S.info.theme ? ` · ${S.info.theme}` : "");
    $("p-swatch").style.background = fill(d.cell.color);
    $("p-color").textContent = d.cell.color;
    $("p-by").textContent = (d.cell.by || "someone") + " · " + new Date(d.cell.at).toLocaleString();
    const alts = $("p-alts");
    alts.replaceChildren();
    for (const a of d.cell.alts || []) alts.append(el("span", "chip", `${a.emoji} ${a.name}`));
    if (!alts.childElementCount) alts.append(el("span", "muted", "—"));
    $("p-inner").textContent = !d.can_open ? "the deepest level" : d.inner_theme ? `theme: ${d.inner_theme}` : "unexplored";
    $("p-open").hidden = !d.can_open;
    $("p-open").onclick = () => go(d.inner_path);
    $("panel").hidden = false;
    anchorPopups();
  } catch (e) {
    toast(e.message);
  }
}

$("panel-close").addEventListener("click", () => {
  $("panel").hidden = true;
  S.selected = null;
  redraw();
});

function askTheme() {
  const last = S.info.trail[S.info.trail.length - 1];
  $("ta-title").textContent = `Inside ${last.emoji || ""} ${last.name}`;
  $("ta-input").value = "";
  $("theme-ask").hidden = false;
  $("ta-input").focus();
}
$("ta-skip").addEventListener("click", () => ($("theme-ask").hidden = true));
$("theme-form").addEventListener("submit", async (e) => {
  e.preventDefault();
  try {
    const r = await api("POST", "api/theme", { path: S.path, theme: $("ta-input").value, nick: S.cfg.user_input ? $("nick").value : "" });
    $("world-theme").textContent = `· ${r.theme}`;
    S.info.theme = r.theme;
    $("theme-ask").hidden = true;
  } catch (err) {
    toast(err.message);
    if (err.status === 409) $("theme-ask").hidden = true;
  }
});

// ---- choosing -------------------------------------------------------------

// offer queues one of this browser's choices and shows the first.
function offer(path, d) {
  if (S.offers.some((o) => o.path === path && o.x === d.x && o.y === d.y)) return;
  S.offers.push({ path, x: d.x, y: d.y, options: d.options, until: Date.now() + d.seconds * 1000 });
  showOffer();
}

function dropOffer(path, x, y) {
  S.offers = S.offers.filter((o) => !(o.path === path && o.x === x && o.y === y));
  showOffer();
}

function showOffer() {
  clearInterval(S.offerTimer);
  const o = S.offers[0];
  $("chooser").hidden = !o;
  if (!o) return;
  $("panel").hidden = true;
  $("ch-where").textContent = `${o.x}:${o.y}` + (o.path ? ` · inside ${trailName()}` : "") +
    (S.offers.length > 1 ? ` · ${S.offers.length - 1} more after this` : "");
  const list = $("ch-options");
  list.replaceChildren();
  o.options.forEach((opt, i) => {
    const b = el("button");
    b.type = "button";
    const sw = el("span", "swatch");
    sw.style.background = fill(opt.color);
    b.append(el("span", "em", opt.emoji), el("span", "", opt.name), sw);
    b.addEventListener("click", () => choose(o, i));
    list.append(b);
  });
  const tick = () => {
    const left = Math.max(0, Math.round((o.until - Date.now()) / 1000));
    $("ch-timer").textContent = left > 0 ? `Pick one — otherwise the map picks in ${left} s.` : "The map is picking…";
  };
  tick();
  S.offerTimer = setInterval(tick, 500);
  anchorPopups();
}

function trailName() {
  const t = S.info && S.info.trail;
  return t && t.length ? t[t.length - 1].name : "";
}

async function choose(o, index) {
  try {
    await api("POST", "api/choose", { path: o.path, x: o.x, y: o.y, index });
  } catch (e) {
    toast(e.message);
  }
  dropOffer(o.path, o.x, o.y);
}

// ---- actions ----------------------------------------------------------------

function go(path) {
  enter(path);
  setHash(false);
}

async function discover(c) {
  const k = key(c.x, c.y);
  if (S.pending.has(k) || S.choosing.has(k)) {
    toast(S.choosing.has(k) ? "Someone is choosing what goes here." : "Someone is already discovering this cell.");
    return;
  }
  try {
    const body = { path: S.path, x: c.x, y: c.y };
    if (S.cfg.user_input) Object.assign(body, { hint: $("hint").value, nick: $("nick").value });
    const r = await api("POST", "api/click", body);
    if (!r.joined) S.mine.add(`${S.path}|${k}`);
    if (r.instant) {
      S.choosing.set(k, true);
      offer(S.path, { x: c.x, y: c.y, options: r.options, seconds: r.seconds });
    } else if (!S.pending.has(k) && !S.cells.has(k) && !S.choosing.has(k)) {
      S.pending.set(k, r.pos); // the choosing event may already have come
    }
    if (!r.joined) $("hint").value = "";
    legend();
    redraw();
  } catch (e) {
    if (e.data && e.data.resting_s) rest(e.data.resting_s);
    else toast(e.message);
  }
}

function tap(c) {
  if (!inBounds(c)) return;
  const cell = S.cells.get(key(c.x, c.y));
  if (cell) {
    S.selected = c;
    showCell(c);
    redraw();
  } else {
    S.selected = null;
    $("panel").hidden = true;
    discover(c);
  }
}

function open(c) {
  if (!inBounds(c) || !S.cells.has(key(c.x, c.y))) return;
  if (S.depth >= S.cfg.max_depth) {
    toast("This is the deepest level.");
    return;
  }
  go(S.path ? `${S.path}/${c.x},${c.y}` : `${c.x},${c.y}`);
}

// ---- input: pointer, touch, keyboard ----------------------------------------

let press = null; // {x, y, id, moved, timer, cam}
let lastTap = { t: 0, k: "" };

canvas.addEventListener("pointerdown", (e) => {
  canvas.setPointerCapture(e.pointerId);
  const p = { x: e.offsetX, y: e.offsetY, id: e.pointerId, moved: false, cam: { ...S.cam }, long: false };
  if (e.pointerType !== "mouse") {
    p.timer = setTimeout(() => {
      p.long = true;
      open(toCell(p.x, p.y));
    }, 550);
  }
  press = p;
});

canvas.addEventListener("pointermove", (e) => {
  const c = toCell(e.offsetX, e.offsetY);
  if (!S.hover || S.hover.x !== c.x || S.hover.y !== c.y) {
    S.hover = e.pointerType === "mouse" ? c : null;
    legend();
    redraw();
  }
  if (!press || press.id !== e.pointerId) return;
  const dx = e.offsetX - press.x;
  const dy = e.offsetY - press.y;
  if (!press.moved && Math.hypot(dx, dy) > 6) {
    press.moved = true;
    clearTimeout(press.timer);
    if (!inner()) canvas.classList.add("dragging");
  }
  if (press.moved && !inner()) {
    S.cam = { x: press.cam.x - dx / S.px, y: press.cam.y - dy / S.px };
    scheduleFetch();
    redraw();
  }
});

function endPress(e) {
  if (!press || press.id !== e.pointerId) return;
  clearTimeout(press.timer);
  canvas.classList.remove("dragging");
  const p = press;
  press = null;
  if (p.moved || p.long || e.type === "pointercancel") return;
  const c = toCell(p.x, p.y);
  const k = key(c.x, c.y);
  const now = performance.now();
  if (lastTap.k === k && now - lastTap.t < 350) {
    lastTap = { t: 0, k: "" };
    open(c);
    return;
  }
  lastTap = { t: now, k };
  tap(c);
}
canvas.addEventListener("pointerup", endPress);
canvas.addEventListener("pointercancel", endPress);
canvas.addEventListener("pointerleave", () => {
  S.hover = null;
  legend();
  redraw();
});
canvas.addEventListener("contextmenu", (e) => e.preventDefault());

document.addEventListener("keydown", (e) => {
  if (e.target instanceof HTMLInputElement) return;
  const step = { ArrowLeft: [-1, 0], ArrowRight: [1, 0], ArrowUp: [0, -1], ArrowDown: [0, 1] }[e.key];
  if (step && !inner()) {
    e.preventDefault();
    S.cam = { x: S.cam.x + step[0], y: S.cam.y + step[1] };
    scheduleFetch();
    redraw();
  } else if (e.key === "Escape") {
    if (!$("panel").hidden) {
      $("panel").hidden = true;
      S.selected = null;
      redraw();
    } else if (inner()) {
      go(S.path.split("/").slice(0, -1).join("/"));
    }
  }
});

$("goto").addEventListener("submit", (e) => {
  e.preventDefault();
  const m = $("goto-input").value.trim().match(/^(-?\d{1,10})\s*[:,\s]\s*(-?\d{1,10})$/);
  if (!m) {
    toast("Type the place as X:Y, e.g. 12:-3");
    return;
  }
  S.cam = { x: Number(m[1]) + 0.5, y: Number(m[2]) + 0.5 };
  S.selected = { x: Number(m[1]), y: Number(m[2]) };
  setHash(false);
  load().catch((err) => toast(err.message));
  redraw();
});

addEventListener("popstate", () => {
  const h = hashState();
  if (h.path !== S.path) enter(h.path, h.x, h.y);
  else if (!inner()) {
    S.cam = { x: h.x + 0.5, y: h.y + 0.5 };
    scheduleFetch();
    redraw();
  }
});

// ---- start ----------------------------------------------------------------

(async function start() {
  try {
    S.cfg = await api("GET", "api/config");
  } catch (e) {
    toast("The server is unreachable: " + e.message);
    return;
  }
  // Without user input, nothing typed is sent: hide the hint and nickname.
  $("hint").closest(".hint-box").hidden = !S.cfg.user_input;
  $("nick").closest(".nick").hidden = !S.cfg.user_input;
  if (S.cfg.resting_s) rest(S.cfg.resting_s);
  resize();
  const h = hashState();
  await enter(h.path, h.x, h.y);
  setHash(true);
})();
