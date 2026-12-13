import { ADMIN_TOKEN_KEY, isUnauthorized } from "./api/client";
import type { TrackerSocket } from "./api/socket";
import { refreshOnReconnect, type SnapshotReconciler } from "./reconcile";

// A rejected WebSocket handshake has no HTTP status in the browser. Refresh
// over HTTP on close too, so an expired login cannot retry forever.
export function watchAdminSnapshot(
  reconciler: SnapshotReconciler,
  socket: TrackerSocket,
  token: string,
  onApplied?: () => void,
): void {
  let leaving = false;
  function failed(err: unknown): void {
    if (!isUnauthorized(err)) {
      console.error("tracker snapshot failed:", err);
      return;
    }
    if (leaving) return;
    leaving = true;
    socket.close();
    if (localStorage.getItem(ADMIN_TOKEN_KEY) === token) localStorage.removeItem(ADMIN_TOKEN_KEY);
    location.replace("/admin");
  }
  refreshOnReconnect(reconciler, (cb) => socket.onStatus(cb), failed, onApplied);
  socket.onStatus((status) => {
    if (status === "closed" && !leaving) void reconciler.refresh().catch(failed);
  });
}
