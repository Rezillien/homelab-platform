// Tracker tooltips with markup in every device-derived field (review of
// homelab!127). Runs under node's own test runner (`npm test`, TypeScript
// directly); a minimal document stands in for the browser's. It has no
// innerHTML at all, so any HTML string in the label path throws here.
import { test } from "node:test";
import assert from "node:assert/strict";
import { labelEl, labelLines } from "../src/map/label.ts";
import type { Position } from "../src/types.ts";

class FakeNode {
  children: FakeNode[] = [];
  tag: string;
  text: string;
  constructor(tag: string, text = "") {
    this.tag = tag;
    this.text = text;
  }
  appendChild(n: FakeNode) { this.children.push(n); return n; }
  get textContent(): string { return this.text + this.children.map((c) => c.textContent).join(""); }
  set innerHTML(_: string) { throw new Error("innerHTML used"); }
}
const doc = {
  createElement: (tag: string) => new FakeNode(tag),
  createTextNode: (text: string) => new FakeNode("#text", text),
} as unknown as Document;

const evil = `<img src=x onerror="alert(1)">`;
const now = Date.UTC(2026, 11, 2, 12, 0, 0);
const at = new Date(now - 90_000).toISOString();

function render(p: Position) {
  const el = labelEl(labelLines(p, now), doc) as unknown as FakeNode;
  return { el, tags: el.children.map((c) => c.tag) };
}

test("first render: an ID and label with markup stay text", () => {
  const { el, tags } = render({ trackerId: evil, label: evil, lat: 52, lon: 21, timestamp: at });
  assert.deepEqual(tags, ["#text"]);
  assert.equal(el.textContent, `${evil} (${evil})`);
});

test("refresh after a shot and a trap: still only text nodes and <br>", () => {
  const { el, tags } = render({
    trackerId: "t1", lat: 52, lon: 21, timestamp: at, speed: 1.5,
    lastShot: { shooterId: evil, at },
    lastTrap: { ownerId: evil, row: 0, col: 0, at },
  });
  assert.deepEqual(tags, ["#text", "br", "#text", "br", "#text"]);
  assert.deepEqual(labelLines({ trackerId: "t1", lat: 52, lon: 21, timestamp: at, speed: 1.5,
    lastShot: { shooterId: evil, at }, lastTrap: { ownerId: evil, row: 0, col: 0, at } }, now), [
    "t1 · 1.5 m/s",
    `💥 shot by ${evil} · 1m ago`,
    `🪤 trapped by ${evil} · 1m ago`,
  ]);
  assert.ok(el.textContent.includes(evil));
});
