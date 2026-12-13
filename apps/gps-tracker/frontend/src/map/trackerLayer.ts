import L from "leaflet";
import type { Position, ShotInfo, TrapInfo } from "../types";
import { TrackerState } from "../trackerState";
import { labelEl, labelLines } from "./label";
import { textEl } from "../util/text";

const trackerIcon = L.divIcon({
  className: "tracker-marker",
  html: "📍",
  iconSize: [24, 24],
  iconAnchor: [12, 24],
});

/**
 * Renders one marker per tracker ID and keeps it in sync as new positions
 * arrive from the initial REST fetch and the live WebSocket feed.
 */
export class TrackerLayer {
  private map: L.Map;
  private markers = new Map<string, L.Marker>();
  private state = new TrackerState();
  private fitDone = false;
  private pinClickListeners = new Set<(trackerId: string) => void>();

  constructor(map: L.Map) {
    this.map = map;
  }

  /** Fires when a tracker's pin is clicked (e.g. to trigger a test shot from it). */
  onPinClick(cb: (trackerId: string) => void): () => void {
    this.pinClickListeners.add(cb);
    return () => this.pinClickListeners.delete(cb);
  }

  setAll(positions: Position[]): void {
    for (const p of positions) this.upsert(p);
    this.fitToMarkers();
  }

  upsert(p: Position): void {
    const merged = this.state.upsert(p);
    const latlng: L.LatLngExpression = [merged.lat, merged.lon];
    let marker = this.markers.get(merged.trackerId);

    if (!marker) {
      const trackerId = merged.trackerId; // captured once per marker, at creation -- a marker's id never changes across updates
      marker = L.marker(latlng, { icon: trackerIcon })
        .addTo(this.map)
        .bindTooltip(textEl(trackerId), { permanent: true, direction: "top", offset: [0, -20] })
        .on("click", () => {
          for (const cb of this.pinClickListeners) cb(trackerId);
        });
      this.markers.set(trackerId, marker);
    } else {
      marker.setLatLng(latlng);
    }

    marker.setTooltipContent(this.label(merged));
  }

  /** Records a live shot event and refreshes that tracker's tooltip immediately. */
  applyShot(trackerId: string, shot: ShotInfo): void {
    const merged = this.state.applyShot(trackerId, shot);
    if (!merged) return; // no known position for this tracker yet -- nothing to update on the map
    this.markers.get(trackerId)?.setTooltipContent(this.label(merged));
  }

  /** Records a live trap event and refreshes that tracker's tooltip immediately. */
  applyTrap(trackerId: string, trap: TrapInfo): void {
    const merged = this.state.applyTrap(trackerId, trap);
    if (!merged) return; // no known position for this tracker yet -- nothing to update on the map
    this.markers.get(trackerId)?.setTooltipContent(this.label(merged));
  }

  /**
   * Toggles a purely-presentational "drawing" style on a tracker's pin --
   * used by the fog page to show which tracker is currently in fog-of-war
   * drawing mode. A no-op on pages that never call it. Doesn't touch
   * TrackerState/the tooltip label; if the pin doesn't exist yet (e.g. this
   * fires before the tracker's first position arrives), it's a no-op --
   * upsert() re-applies drawing state itself isn't tracked here, so a race
   * like that just means the badge appears on the next call instead.
   */
  setDrawing(trackerId: string, drawing: boolean): void {
    this.markers.get(trackerId)?.getElement()?.classList.toggle("tracker-marker-drawing", drawing);
  }

  /**
   * Re-renders every tooltip so "Ns ago" stays current between actual
   * position/shot events -- call on an interval (see main.ts). Doesn't
   * touch any stored data, just redraws from what's already known.
   */
  refreshLabels(): void {
    for (const [id, marker] of this.markers) {
      const pos = this.state.get(id);
      if (pos) marker.setTooltipContent(this.label(pos));
    }
  }

  /** Tracker IDs with a pin, and the merged position behind one (SnapshotReconciler's view). */
  ids(): Iterable<string> {
    return this.markers.keys();
  }

  current(trackerId: string): Position | undefined {
    return this.state.get(trackerId);
  }

  /** Frames the map around the trackers, once (after the first snapshot). */
  fitOnce(): void {
    this.fitToMarkers();
  }

  /** Drops a tracker's pin, e.g. after the server expires it for inactivity. */
  remove(trackerId: string): void {
    const marker = this.markers.get(trackerId);
    if (!marker) return;
    marker.remove();
    this.markers.delete(trackerId);
    this.state.remove(trackerId);
  }

  // A DOM node, never a string: Leaflet would set a string as innerHTML.
  // The first render and every refresh (shots, traps, refreshLabels) go
  // through here.
  private label(p: Position): HTMLElement {
    return labelEl(labelLines(p));
  }

  /** Frames the map around all known trackers, once, the first time we have any. */
  private fitToMarkers(): void {
    if (this.fitDone || this.markers.size === 0) return;
    const group = L.featureGroup([...this.markers.values()]);
    this.map.fitBounds(group.getBounds().pad(0.3));
    this.fitDone = true;
  }
}

