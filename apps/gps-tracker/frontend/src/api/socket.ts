import type { CellDrawnData, DrawModeData, Position, RemovedData, ShotData, TrappedData, WSMessage } from "../types";

export type ConnectionStatus = "connecting" | "open" | "closed";

const MIN_RECONNECT_DELAY_MS = 1000;
const MAX_RECONNECT_DELAY_MS = 15000;

/**
 * A WebSocket client for the tracker feed that reconnects with backoff on
 * drop. Consumers subscribe via onPosition/onStatus instead of touching the
 * socket directly.
 */
export class TrackerSocket {
  private ws: WebSocket | null = null;
  private reconnectDelay = MIN_RECONNECT_DELAY_MS;
  private closedByUser = false;
  private positionListeners = new Set<(p: Position) => void>();
  private removedListeners = new Set<(r: RemovedData) => void>();
  private shotListeners = new Set<(s: ShotData) => void>();
  private cellDrawnListeners = new Set<(c: CellDrawnData) => void>();
  private trappedListeners = new Set<(t: TrappedData) => void>();
  private drawModeListeners = new Set<(d: DrawModeData) => void>();
  private gridResetListeners = new Set<() => void>();
  private locatoonCellDrawnListeners = new Set<(c: CellDrawnData) => void>();
  private locatoonResetListeners = new Set<() => void>();
  private statusListeners = new Set<(s: ConnectionStatus) => void>();
  private token = "";

  /** token is the caller's admin or team session token -- /ws now requires
   * one (see internal/api/hub.go's ServeWS), sent as ?token= since a
   * WebSocket upgrade request can't carry a custom Authorization header
   * from browser JS. */
  connect(token: string): void {
    this.token = token;
    this.closedByUser = false;
    this.open();
  }

  close(): void {
    this.closedByUser = true;
    this.ws?.close();
  }

  onPosition(cb: (p: Position) => void): () => void {
    this.positionListeners.add(cb);
    return () => this.positionListeners.delete(cb);
  }

  onRemoved(cb: (r: RemovedData) => void): () => void {
    this.removedListeners.add(cb);
    return () => this.removedListeners.delete(cb);
  }

  onShot(cb: (s: ShotData) => void): () => void {
    this.shotListeners.add(cb);
    return () => this.shotListeners.delete(cb);
  }

  onCellDrawn(cb: (c: CellDrawnData) => void): () => void {
    this.cellDrawnListeners.add(cb);
    return () => this.cellDrawnListeners.delete(cb);
  }

  onTrapped(cb: (t: TrappedData) => void): () => void {
    this.trappedListeners.add(cb);
    return () => this.trappedListeners.delete(cb);
  }

  onDrawMode(cb: (d: DrawModeData) => void): () => void {
    this.drawModeListeners.add(cb);
    return () => this.drawModeListeners.delete(cb);
  }

  onGridReset(cb: () => void): () => void {
    this.gridResetListeners.add(cb);
    return () => this.gridResetListeners.delete(cb);
  }

  onLocatoonCellDrawn(cb: (c: CellDrawnData) => void): () => void {
    this.locatoonCellDrawnListeners.add(cb);
    return () => this.locatoonCellDrawnListeners.delete(cb);
  }

  onLocatoonReset(cb: () => void): () => void {
    this.locatoonResetListeners.add(cb);
    return () => this.locatoonResetListeners.delete(cb);
  }

  onStatus(cb: (s: ConnectionStatus) => void): () => void {
    this.statusListeners.add(cb);
    return () => this.statusListeners.delete(cb);
  }

  private open(): void {
    const proto = location.protocol === "https:" ? "wss:" : "ws:";
    const url = `${proto}//${location.host}/ws?token=${encodeURIComponent(this.token)}`;

    this.emitStatus("connecting");
    const ws = new WebSocket(url);
    this.ws = ws;

    ws.onopen = () => {
      this.reconnectDelay = MIN_RECONNECT_DELAY_MS;
      this.emitStatus("open");
    };

    ws.onmessage = (event) => {
      let msg: WSMessage;
      try {
        msg = JSON.parse(event.data);
      } catch {
        return;
      }
      if (msg.type === "position") {
        for (const cb of this.positionListeners) cb(msg.data);
      } else if (msg.type === "removed") {
        for (const cb of this.removedListeners) cb(msg.data);
      } else if (msg.type === "shot") {
        for (const cb of this.shotListeners) cb(msg.data);
      } else if (msg.type === "cell-drawn") {
        for (const cb of this.cellDrawnListeners) cb(msg.data);
      } else if (msg.type === "trapped") {
        for (const cb of this.trappedListeners) cb(msg.data);
      } else if (msg.type === "draw-mode") {
        for (const cb of this.drawModeListeners) cb(msg.data);
      } else if (msg.type === "grid-reset") {
        for (const cb of this.gridResetListeners) cb();
      } else if (msg.type === "locatoon-cell-drawn") {
        for (const cb of this.locatoonCellDrawnListeners) cb(msg.data);
      } else if (msg.type === "locatoon-reset") {
        for (const cb of this.locatoonResetListeners) cb();
      }
    };

    ws.onclose = () => {
      this.emitStatus("closed");
      if (!this.closedByUser) this.scheduleReconnect();
    };

    ws.onerror = () => {
      ws.close();
    };
  }

  private scheduleReconnect(): void {
    setTimeout(() => {
      if (this.closedByUser) return;
      this.open();
    }, this.reconnectDelay);
    this.reconnectDelay = Math.min(this.reconnectDelay * 2, MAX_RECONNECT_DELAY_MS);
  }

  private emitStatus(s: ConnectionStatus): void {
    for (const cb of this.statusListeners) cb(s);
  }
}
