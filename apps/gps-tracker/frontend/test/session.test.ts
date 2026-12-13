// Admin map session expiry: run with `npm test`. Drives the real
// fetchTrackers() through refreshOnReconnect() with a stubbed fetch, so the
// error main.ts's onError sees is exactly what the client throws.
import { test, afterEach } from "node:test";
import assert from "node:assert/strict";
import { ApiError, fetchTrackers, isUnauthorized, setSessionKind } from "../src/api/client.ts";
import { SnapshotReconciler, refreshOnReconnect, type TrackerView } from "../src/reconcile.ts";

const store = new Map<string, string>([["admin_token", "stale-token"]]);
globalThis.localStorage = {
  getItem: (k: string) => store.get(k) ?? null,
  setItem: (k: string, v: string) => void store.set(k, v),
  removeItem: (k: string) => void store.delete(k),
} as Storage;
setSessionKind("admin");

const realFetch = globalThis.fetch;
afterEach(() => {
  globalThis.fetch = realFetch;
});

const noView: TrackerView = { ids: () => [], current: () => undefined, upsert() {}, remove() {} };

/** What onError gets from one page-load refresh when fetch does `respond`. */
async function refreshError(respond: (...args: Parameters<typeof fetch>) => Promise<Response>): Promise<unknown> {
  globalThis.fetch = respond as typeof fetch;
  let seen: unknown = "no error";
  refreshOnReconnect(new SnapshotReconciler(noView, fetchTrackers), () => {}, (err) => (seen = err));
  await new Promise((res) => setImmediate(res));
  return seen;
}

test("a 401 on refresh reaches onError as an unauthorized ApiError", async () => {
  const err = await refreshError(async () => new Response("", { status: 401 }));
  assert.ok(err instanceof ApiError);
  assert.equal(err.status, 401);
  assert.equal(isUnauthorized(err), true);
  assert.match(String(err), /401/, "admin.ts still string-matches the status");
});

test("a 403 on refresh is not treated as an expired session", async () => {
  const err = await refreshError(async () => new Response("", { status: 403 }));
  assert.ok(err instanceof ApiError);
  assert.equal(isUnauthorized(err), false);
});

test("a network error on refresh is not treated as an expired session", async () => {
  const err = await refreshError(async () => {
    throw new TypeError("fetch failed");
  });
  assert.ok(err instanceof TypeError);
  assert.equal(isUnauthorized(err), false);
});

test("the refresh sends the admin token", async () => {
  let auth: string | null = null;
  await refreshError(async (...args: Parameters<typeof fetch>) => {
    auth = new Headers(args[1]?.headers).get("Authorization");
    return new Response("[]", { status: 200 });
  });
  assert.equal(auth, "Bearer stale-token");
});
