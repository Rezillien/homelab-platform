"use strict";

// Model output is untrusted text: it only ever reaches the page through
// textContent, never innerHTML.

const $ = (id) => document.getElementById(id);
const el = (tag, cls, text) => {
  const e = document.createElement(tag);
  if (cls) e.className = cls;
  if (text !== undefined) e.textContent = text;
  return e;
};

const state = {
  presets: [],
  current: null, // preset id or "custom"
  inputs: {}, // per task, so switching back keeps edits
  customSchema: null,
  running: null, // AbortController
};

const CUSTOM = {
  id: "custom",
  title: "Your own schema",
  emoji: "🧩",
  blurb: "Write any schema (type, properties, required, enum, items, ranges, pattern) and a request.",
  input: "Three made-up board games for a rainy afternoon.",
  schema: {
    type: "object",
    additionalProperties: false,
    required: ["games"],
    properties: {
      games: {
        type: "array",
        minItems: 3,
        maxItems: 3,
        items: {
          type: "object",
          additionalProperties: false,
          required: ["name", "emoji", "players", "minutes", "pitch"],
          properties: {
            name: { type: "string" },
            emoji: { type: "string" },
            players: { type: "integer", minimum: 1, maximum: 8 },
            minutes: { type: "integer", minimum: 10, maximum: 180 },
            pitch: { type: "string", maxLength: 160 },
          },
        },
      },
    },
  },
};

// ---- status ---------------------------------------------------------------

async function refreshStatus() {
  const dot = $("status-dot");
  const text = $("status-text");
  try {
    const r = await fetch("api/status", { cache: "no-store" });
    const s = await r.json();
    dot.className = "dot " + (!s.ready ? "down" : s.busy ? "busy" : "ready");
    if (!s.ready) text.textContent = s.error || "model unavailable";
    else text.textContent = (s.busy ? "busy · " : "ready · ") + modelName(s.model);
    $("footer-model").textContent = s.ready
      ? `Model: ${s.model} with ${s.context.toLocaleString()} tokens of context, on an RTX 2070 SUPER (8 GB) in a home k3s cluster.`
      : "";
  } catch {
    dot.className = "dot down";
    text.textContent = "demo server unreachable";
  }
}

function modelName(file) {
  return (file || "model").replace(/\.gguf$/i, "");
}

// ---- tasks ----------------------------------------------------------------

function tasks() {
  return [...state.presets, CUSTOM];
}

function renderPresets() {
  const nav = $("presets");
  nav.replaceChildren();
  for (const p of tasks()) {
    const b = el("button");
    b.type = "button";
    b.append(el("span", "", p.emoji), el("span", "", p.title));
    b.setAttribute("aria-pressed", String(p.id === state.current));
    b.addEventListener("click", () => select(p.id));
    nav.append(b);
  }
}

function select(id) {
  if (state.current) state.inputs[state.current] = $("input").value;
  state.current = id;
  const p = tasks().find((t) => t.id === id);
  $("blurb").textContent = p.blurb;
  $("input").value = state.inputs[id] ?? p.input;

  const custom = id === "custom";
  const schema = custom ? state.customSchema ?? p.schema : p.schema;
  $("schema").value = JSON.stringify(schema, null, 2);
  $("schema").readOnly = !custom;
  $("schema-note").textContent = custom ? "· editable" : "· read-only";
  $("edit-schema").hidden = custom;
  if (custom) $("schema-box").open = true;
  renderPresets();
}

$("edit-schema").addEventListener("click", () => {
  state.customSchema = JSON.parse($("schema").value);
  state.inputs.custom = $("input").value;
  select("custom");
  $("schema").focus();
});

$("schema").addEventListener("input", () => {
  if (state.current !== "custom") return;
  try {
    state.customSchema = JSON.parse($("schema").value);
  } catch {
    // keep the last good one; the server reports the problem on Generate
  }
});

$("constrained").addEventListener("change", () => {
  $("constrained-help").textContent = $("constrained").checked
    ? "The schema becomes a grammar: tokens that would break it can't be picked."
    : "Off: the schema is only in the prompt. The model may or may not follow it.";
});

// ---- tabs -----------------------------------------------------------------

function showTab(raw) {
  $("tab-raw").setAttribute("aria-selected", String(raw));
  $("tab-view").setAttribute("aria-selected", String(!raw));
  $("raw").hidden = !raw;
  $("view").hidden = raw;
}
$("tab-raw").addEventListener("click", () => showTab(true));
$("tab-view").addEventListener("click", () => showTab(false));

// ---- generate -------------------------------------------------------------

$("go").addEventListener("click", generate);
$("stop").addEventListener("click", () => state.running?.abort());
$("input").addEventListener("keydown", (e) => {
  if (e.key === "Enter" && (e.ctrlKey || e.metaKey)) generate();
});

function setRunning(on) {
  $("go").disabled = on;
  $("go").textContent = on ? "Generating…" : "Generate";
  $("stop").hidden = !on;
  $("raw").classList.toggle("streaming", on);
}

function setStats(s) {
  const f = (v, unit, digits = 0) => (v ? `${v.toFixed(digits)} ${unit}` : "–");
  $("s-first").textContent = s ? f(s.first_token_ms / 1000, "s", 2) : "–";
  $("s-speed").textContent = s ? f(s.tokens_per_second, "tok/s", 1) : "–";
  $("s-tokens").textContent = s && s.generated_tokens ? String(s.generated_tokens) : "–";
  $("s-total").textContent = s ? f(s.total_ms / 1000, "s", 1) : "–";
}

function verdict(kind, title, lines) {
  const v = $("verdict");
  v.hidden = !kind;
  if (!kind) return;
  v.className = "verdict " + kind;
  v.replaceChildren(el("strong", "", title));
  if (lines && lines.length) {
    const ul = el("ul");
    for (const l of lines) ul.append(el("li", "", l));
    v.append(ul);
  }
}

async function generate() {
  if (state.running) return;
  const id = state.current;
  const body = { preset: id, input: $("input").value, constrained: $("constrained").checked };
  if (id === "custom") {
    try {
      body.schema = JSON.parse($("schema").value);
    } catch (e) {
      verdict("bad", "The schema isn't valid JSON.", [e.message]);
      return;
    }
  }
  const schema = id === "custom" ? body.schema : tasks().find((t) => t.id === id).schema;

  const ctrl = new AbortController();
  state.running = ctrl;
  setRunning(true);
  setStats(null);
  verdict(null);
  $("raw").textContent = "";
  $("view").replaceChildren(el("p", "muted empty", "Waiting for the first token…"));
  showTab(true);
  const started = performance.now();
  let firstToken = 0;

  try {
    const r = await fetch("api/generate", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(body),
      signal: ctrl.signal,
    });
    if (!r.ok) {
      const e = await r.json().catch(() => ({}));
      throw new Error(e.error || `HTTP ${r.status}`);
    }
    await readEvents(r.body, (event, data) => {
      if (event === "token") {
        if (!firstToken) {
          firstToken = performance.now() - started;
          $("s-first").textContent = `${(firstToken / 1000).toFixed(2)} s`;
        }
        $("raw").textContent += data.t;
        $("raw").scrollTop = $("raw").scrollHeight;
      } else if (event === "done") {
        finish(data, schema);
      } else if (event === "error") {
        throw new Error(data.message);
      }
    });
  } catch (e) {
    if (e.name === "AbortError") verdict("bad", "Stopped.", []);
    else verdict("bad", "Something went wrong.", [e.message]);
    $("view").replaceChildren(el("p", "muted empty", "No result."));
  } finally {
    state.running = null;
    setRunning(false);
    refreshStatus();
  }
}

function finish(d, schema) {
  setStats(d.stats);
  if (d.parse_error) {
    verdict("bad", "✗ Not valid JSON", [d.parse_error]);
    $("view").replaceChildren(el("p", "muted empty", "Nothing to render: the reply doesn't parse. See Raw output."));
    return;
  }
  if (d.valid) verdict("ok", "✓ Valid JSON that matches the schema");
  else verdict("bad", `✗ Parses, but breaks the schema in ${d.errors.length} place${d.errors.length === 1 ? "" : "s"}`, d.errors);
  $("view").replaceChildren(render(d.value, schema, true));
  showTab(false);
}

// Minimal Server-Sent Events reader for a fetch body.
async function readEvents(stream, onEvent) {
  const reader = stream.pipeThrough(new TextDecoderStream()).getReader();
  let buf = "";
  for (;;) {
    const { value, done } = await reader.read();
    if (done) break;
    buf += value;
    let i;
    while ((i = buf.indexOf("\n\n")) >= 0) {
      const block = buf.slice(0, i);
      buf = buf.slice(i + 2);
      let event = "message";
      let data = "";
      for (const line of block.split("\n")) {
        if (line.startsWith("event: ")) event = line.slice(7);
        else if (line.startsWith("data: ")) data += line.slice(6);
      }
      if (data) onEvent(event, JSON.parse(data));
    }
  }
}

// ---- rendering: any JSON value, guided by its schema ----------------------

const HEAD_KEYS = ["title", "name"];

function label(key) {
  const s = key.replace(/_/g, " ");
  return s.charAt(0).toUpperCase() + s.slice(1);
}

function render(v, schema, top) {
  schema = schema || {};
  if (v === null) return el("span", "null", "none");
  if (Array.isArray(v)) return renderArray(v, schema);
  if (typeof v === "object") return renderObject(v, schema, top);
  if (typeof v === "number" && typeof schema.maximum === "number") {
    const min = typeof schema.minimum === "number" ? schema.minimum : 0;
    if (schema.maximum - min <= 100) return meter(v, min, schema.maximum);
  }
  if (schema.enum) return el("span", "enum " + String(v).replace(/[^a-z]/gi, ""), String(v));
  return el("span", "", String(v));
}

function meter(v, min, max) {
  const m = el("span", "meter");
  const bar = el("span", "bar");
  const fill = el("span", "fill");
  const pct = Math.max(0, Math.min(1, (v - min) / (max - min || 1)));
  fill.style.width = `${Math.round(pct * 100)}%`;
  bar.append(fill);
  m.append(bar, el("span", "n", `${v} / ${max}`));
  return m;
}

function renderObject(o, schema, top) {
  const props = schema.properties || {};
  const wrap = el("div");
  const keys = Object.keys(o);
  const head = HEAD_KEYS.find((k) => typeof o[k] === "string");
  const skip = new Set();
  if (head) {
    const h = el("div", "card-head");
    if (typeof o.emoji === "string") {
      h.append(el("span", top ? "big" : "", o.emoji));
      skip.add("emoji");
    }
    const t = el("div");
    t.append(el(top ? "h2" : "strong", "", o[head]));
    const tagKey = keys.find((k) => k !== head && props[k] && props[k].enum && typeof o[k] === "string");
    if (tagKey) {
      t.append(el("div", "tag", `${label(tagKey)}: `));
      t.lastChild.append(render(o[tagKey], props[tagKey]));
      skip.add(tagKey);
    }
    h.append(t);
    wrap.append(h);
    skip.add(head);
  }
  const dl = el("dl", "kv");
  for (const k of keys) {
    if (skip.has(k)) continue;
    dl.append(el("dt", "", label(k)));
    const dd = el("dd");
    dd.append(render(o[k], props[k]));
    dl.append(dd);
  }
  if (dl.childElementCount) wrap.append(dl);
  return wrap;
}

function renderArray(a, schema) {
  const items = schema.items || {};
  if (a.length === 0) return el("span", "null", "empty");
  if (a.every((x) => x === null || typeof x !== "object")) {
    const long = a.some((x) => String(x).length > 40);
    if (!long) {
      const c = el("div", "chips");
      for (const x of a) c.append(el("span", "chip", String(x)));
      return c;
    }
  }
  const ordered = a.every((x) => typeof x === "string") || "place" in (items.properties || {});
  const list = el(ordered ? "ol" : "ul", "items");
  for (const x of a) {
    const li = el("li");
    li.append(render(x, items));
    list.append(li);
  }
  return list;
}

// ---- start ----------------------------------------------------------------

(async function start() {
  refreshStatus();
  setInterval(refreshStatus, 15000);
  try {
    const r = await fetch("api/presets");
    state.presets = await r.json();
  } catch {
    state.presets = [];
  }
  select(state.presets.length ? state.presets[0].id : "custom");
})();
