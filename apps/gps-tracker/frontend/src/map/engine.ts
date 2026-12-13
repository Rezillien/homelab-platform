import L from "leaflet";
import { textEl } from "../util/text";

export interface DrawableSpec {
  id: string;
  lat: number;
  lon: number;
  /** Which renderer to use — "marker" is built in; register more for powerups later. */
  kind: string;
  /** Emoji or short text shown on the default marker renderer. */
  icon?: string;
  label?: string;
  /** If set, the drawable removes itself after this many ms. */
  ttlMs?: number;
  meta?: Record<string, unknown>;
}

export type DrawableRenderer = (spec: DrawableSpec) => L.Layer;

/**
 * Renders arbitrary map objects ("drawables") by kind, keyed by id.
 *
 * This exists so future features — powerups, zones, pings — can be added by
 * calling registerRenderer() with a new kind, without touching the engine or
 * the code that decides *when* to draw something. Anything that produces a
 * DrawableSpec (a map click today, a powerup-spawned event later) can drive
 * it through the same spawn()/remove() calls.
 */
export class DrawEngine {
  private map: L.Map;
  private renderers = new Map<string, DrawableRenderer>();
  private active = new Map<string, { layer: L.Layer; timer?: ReturnType<typeof setTimeout> }>();

  constructor(map: L.Map) {
    this.map = map;
    this.registerRenderer("marker", defaultMarkerRenderer);
  }

  registerRenderer(kind: string, renderer: DrawableRenderer): void {
    this.renderers.set(kind, renderer);
  }

  spawn(spec: DrawableSpec): void {
    this.remove(spec.id);

    const renderer = this.renderers.get(spec.kind);
    if (!renderer) {
      console.warn(`DrawEngine: no renderer registered for kind "${spec.kind}"`);
      return;
    }

    const layer = renderer(spec).addTo(this.map);
    const timer = spec.ttlMs
      ? setTimeout(() => this.remove(spec.id), spec.ttlMs)
      : undefined;
    this.active.set(spec.id, { layer, timer });
  }

  remove(id: string): void {
    const entry = this.active.get(id);
    if (!entry) return;
    if (entry.timer) clearTimeout(entry.timer);
    this.map.removeLayer(entry.layer);
    this.active.delete(id);
  }

  clear(): void {
    for (const id of [...this.active.keys()]) this.remove(id);
  }

  has(id: string): boolean {
    return this.active.has(id);
  }
}

function defaultMarkerRenderer(spec: DrawableSpec): L.Layer {
  const icon = L.divIcon({
    className: "drawable-marker",
    html: textEl(spec.icon ?? "⭐"),
    iconSize: [28, 28],
    iconAnchor: [14, 14],
  });
  const marker = L.marker([spec.lat, spec.lon], { icon });
  if (spec.label) marker.bindTooltip(textEl(spec.label), { direction: "top", offset: [0, -14] });
  return marker;
}
