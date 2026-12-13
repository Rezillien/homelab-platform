// Run with `npm test` (node's built-in runner; Node 22.18+ runs
// TypeScript directly). No DOM: the reconciler only sees a TrackerView.
import { test } from "node:test";
import assert from "node:assert/strict";
import { SnapshotReconciler, refreshOnReconnect, type TrackerView } from "../src/reconcile.ts";
import type { Position } from "../src/types.ts";

function pos(trackerId: string, second: number, lat = 52): Position {
  return { trackerId, lat, lon: 21, timestamp: new Date(Date.UTC(2026, 10, 30, 12, 0, second)).toISOString() };
}

class FakeView implements TrackerView {
  m = new Map<string, Position>();
  ids() { return this.m.keys(); }
  current(id: string) { return this.m.get(id); }
  upsert(p: Position) { this.m.set(p.trackerId, p); }
  remove(id: string) { this.m.delete(id); }
  sorted() { return [...this.m.keys()].sort(); }
}

/** A snapshot fetch the test resolves by hand, to control timing. */
function deferredFetches() {
  const pending: ((ps: Position[]) => void)[] = [];
  const fetch = () => new Promise<Position[]>((resolve) => pending.push(resolve));
  return { fetch, pending };
}

test("a tracker removed while the socket was down disappears after reconnect", async () => {
  const view = new FakeView();
  const snapshots = [[pos("a", 1), pos("b", 1)], [pos("a", 5)]];
  const r = new SnapshotReconciler(view, async () => snapshots.shift()!);
  await r.refresh();
  assert.deepEqual(view.sorted(), ["a", "b"]);
  // Outage: b's "removed" event was missed. Reconnect refreshes.
  await r.refresh();
  assert.deepEqual(view.sorted(), ["a"]);
  assert.equal(view.current("a")!.timestamp, pos("a", 5).timestamp);
});

test("live events during the request win over the snapshot", async () => {
  const view = new FakeView();
  const { fetch, pending } = deferredFetches();
  const r = new SnapshotReconciler(view, fetch);
  view.upsert(pos("old", 0));
  const done = r.refresh();
  // While the request is in flight: a new tracker reports, and one is removed.
  r.position(pos("new", 9));
  view.upsert(pos("gone", 0));
  r.removed("gone");
  r.position(pos("moved", 9, 53));
  // The snapshot was taken before those events.
  pending[0]([pos("gone", 2), pos("moved", 2, 50), pos("old", 2)]);
  assert.equal(await done, true);
  assert.deepEqual(view.sorted(), ["moved", "new", "old"]);
  assert.equal(view.current("moved")!.lat, 53, "the live position must not be replaced by the older snapshot");
  assert.equal(view.current("old")!.timestamp, pos("old", 2).timestamp);
});

test("a late snapshot from an earlier reconnect is ignored", async () => {
  const view = new FakeView();
  const { fetch, pending } = deferredFetches();
  const r = new SnapshotReconciler(view, fetch);
  const first = r.refresh();
  const second = r.refresh();
  pending[1]([pos("a", 5)]); // the newer one lands first
  assert.equal(await second, true);
  pending[0]([pos("a", 1), pos("stale", 1)]); // then the old one
  assert.equal(await first, false);
  assert.deepEqual(view.sorted(), ["a"]);
  assert.equal(view.current("a")!.timestamp, pos("a", 5).timestamp);
});

test("a snapshot never moves a tracker back in time", async () => {
  const view = new FakeView();
  view.upsert(pos("a", 9));
  const r = new SnapshotReconciler(view, async () => [pos("a", 3)]);
  await r.refresh();
  assert.equal(view.current("a")!.timestamp, pos("a", 9).timestamp);
});

test("every open refreshes, the first one included", async () => {
  const view = new FakeView();
  let calls = 0;
  const r = new SnapshotReconciler(view, async () => {
    calls++;
    return [pos("a", calls)];
  });
  let emit: (s: "connecting" | "open" | "closed") => void = () => {};
  let applied = 0;
  refreshOnReconnect(r, (cb) => (emit = cb), assert.fail, () => applied++);
  emit("connecting");
  emit("open"); // the first open refreshes too: the initial fetch predates the subscription
  await new Promise((res) => setImmediate(res));
  assert.equal(calls, 2);
  for (let i = 0; i < 3; i++) {
    emit("closed");
    emit("connecting");
    emit("open");
    await new Promise((res) => setImmediate(res));
  }
  assert.equal(calls, 5);
  assert.equal(applied, 4); // the page-load fetch was superseded by the first open's
});

test("a tracker removed between the initial fetch and the first open disappears", async () => {
  const view = new FakeView();
  const { fetch, pending } = deferredFetches();
  const r = new SnapshotReconciler(view, fetch);
  let emit: (s: "connecting" | "open" | "closed") => void = () => {};
  refreshOnReconnect(r, (cb) => (emit = cb), assert.fail);
  // The page-load snapshot still has "gone"; the server removes it before
  // the socket subscribes, so no live "removed" event ever arrives.
  pending[0]([pos("a", 1), pos("gone", 1)]);
  await new Promise((res) => setImmediate(res));
  assert.deepEqual(view.sorted(), ["a", "gone"]);
  emit("connecting");
  emit("open");
  assert.equal(pending.length, 2);
  pending[1]([pos("a", 2)]);
  await new Promise((res) => setImmediate(res));
  assert.deepEqual(view.sorted(), ["a"]);
});

test("an initial fetch that lands after the first open's refresh is dropped", async () => {
  const view = new FakeView();
  const { fetch, pending } = deferredFetches();
  const r = new SnapshotReconciler(view, fetch);
  let emit: (s: "connecting" | "open" | "closed") => void = () => {};
  refreshOnReconnect(r, (cb) => (emit = cb), assert.fail);
  emit("open");
  pending[1]([pos("a", 2)]);
  await new Promise((res) => setImmediate(res));
  pending[0]([pos("a", 1), pos("gone", 1)]); // the older, slower request
  await new Promise((res) => setImmediate(res));
  assert.deepEqual(view.sorted(), ["a"]);
  assert.equal(view.current("a")!.timestamp, pos("a", 2).timestamp);
});
