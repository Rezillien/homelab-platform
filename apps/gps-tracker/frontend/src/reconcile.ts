import type { Position } from "./types";

/** What a tracking view (map or board) exposes to the reconciler. */
export interface TrackerView {
  ids(): Iterable<string>;
  current(trackerId: string): Position | undefined;
  upsert(p: Position): void;
  remove(trackerId: string): void;
}

/**
 * Keeps a view in step with the server across WebSocket outages.
 *
 * Live events go through position()/removed(). refresh() fetches the
 * authorized snapshot (admin: every tracker, team: its own) and, when it
 * lands:
 *   - drops trackers the snapshot doesn't have (removed or reassigned while
 *     the socket was down), unless a live event touched them meanwhile;
 *   - upserts the snapshot's positions, except where a live event arrived
 *     during the request or the view already has a newer report;
 *   - is ignored if a later refresh() started meanwhile (repeated
 *     reconnects), so a late, older snapshot can't undo a newer one.
 *
 * No DOM or Leaflet here, so test/reconcile.test.ts can drive it directly.
 */
export class SnapshotReconciler {
  private generation = 0;
  private touched = new Set<string>();
  private view: TrackerView;
  private fetchSnapshot: () => Promise<Position[]>;

  constructor(view: TrackerView, fetchSnapshot: () => Promise<Position[]>) {
    this.view = view;
    this.fetchSnapshot = fetchSnapshot;
  }

  position(p: Position): void {
    this.touched.add(p.trackerId);
    this.view.upsert(p);
  }

  removed(trackerId: string): void {
    this.touched.add(trackerId);
    this.view.remove(trackerId);
  }

  /** Resolves true if this snapshot was applied, false if a newer refresh superseded it. */
  async refresh(): Promise<boolean> {
    const generation = ++this.generation;
    this.touched = new Set();
    const snapshot = await this.fetchSnapshot();
    if (generation !== this.generation) return false;

    const inSnapshot = new Set(snapshot.map((p) => p.trackerId));
    for (const id of [...this.view.ids()]) {
      if (!inSnapshot.has(id) && !this.touched.has(id)) this.view.remove(id);
    }
    for (const p of snapshot) {
      if (this.touched.has(p.trackerId)) continue;
      const cur = this.view.current(p.trackerId);
      if (cur && Date.parse(cur.timestamp) > Date.parse(p.timestamp)) continue;
      this.view.upsert(p);
    }
    return true;
  }
}

/**
 * Wires a reconciler to a socket's status: refresh once now, so the map
 * fills while the socket connects, and again on every "open", the first one
 * included. A change between that first fetch and the subscription would
 * otherwise reach neither the snapshot nor a live event. The generation
 * check in refresh() drops whichever earlier fetch lands late.
 */
export function refreshOnReconnect(
  reconciler: SnapshotReconciler,
  onStatus: (cb: (s: "connecting" | "open" | "closed") => void) => unknown,
  onError: (err: unknown) => void,
  onApplied: () => void = () => {},
): void {
  const refresh = () =>
    reconciler
      .refresh()
      .then((applied) => {
        if (applied) onApplied();
      })
      .catch(onError);
  refresh();
  onStatus((s) => {
    if (s === "open") refresh();
  });
}
