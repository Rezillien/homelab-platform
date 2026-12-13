import type { Position } from "../types";
import { relativeTime } from "../util/time.ts";

// A tracker pin's tooltip. Every field in it comes from devices or players
// (tracker ID, label, shooter, trap owner), so it is built from text nodes
// and <br> elements only: markup in any of them stays literal. No Leaflet
// here, so test/label.test.ts can run it in node.

/** The tooltip's lines, as plain text. */
export function labelLines(p: Position, now = Date.now()): string[] {
  const speed = p.speed !== undefined ? ` · ${p.speed.toFixed(1)} m/s` : "";
  // trackerId (from owner.id on Meshtastic boards) is what keeps pins from clashing between
  // same-model devices — label is purely a friendlier display name over it, when set.
  const name = p.label ? `${p.label} (${p.trackerId})` : p.trackerId;
  const lines = [`${name}${speed}`];
  if (p.lastShot) lines.push(`💥 shot by ${p.lastShot.shooterId} · ${relativeTime(p.lastShot.at, now)}`);
  if (p.lastTrap) lines.push(`🪤 trapped by ${p.lastTrap.ownerId} · ${relativeTime(p.lastTrap.at, now)}`);
  return lines;
}

/** The lines as one element: a text node per line, <br> between them. */
export function labelEl(lines: string[], doc: Document = document): HTMLElement {
  const el = doc.createElement("span");
  lines.forEach((line, i) => {
    if (i > 0) el.appendChild(doc.createElement("br"));
    el.appendChild(doc.createTextNode(line));
  });
  return el;
}
