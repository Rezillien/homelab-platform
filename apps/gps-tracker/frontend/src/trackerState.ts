import type { Position, ShotInfo, TrapInfo } from "./types";

/**
 * Tracks the latest known Position per tracker ID, merging in live shot
 * and trap events so they don't get discarded by a later position update
 * that doesn't itself carry lastShot/lastTrap (see types.ts's
 * Position.lastShot doc for why a position update never carries one).
 * Shared by the map (TrackerLayer) and the board table so this merge
 * behavior -- a real correctness detail, not just formatting -- can't
 * drift between the two.
 */
export class TrackerState {
  private positions = new Map<string, Position>();

  /** Merges an incoming position report, returning the merged record to render. */
  upsert(p: Position): Position {
    const prev = this.positions.get(p.trackerId);
    const merged: Position = { ...p, lastShot: p.lastShot ?? prev?.lastShot, lastTrap: p.lastTrap ?? prev?.lastTrap };
    this.positions.set(p.trackerId, merged);
    return merged;
  }

  /** Merges a live shot event. Returns undefined if this tracker has no known position yet. */
  applyShot(trackerId: string, shot: ShotInfo): Position | undefined {
    const prev = this.positions.get(trackerId);
    if (!prev) return undefined;
    const merged: Position = { ...prev, lastShot: shot };
    this.positions.set(trackerId, merged);
    return merged;
  }

  /** Merges a live trap event. Returns undefined if this tracker has no known position yet. */
  applyTrap(trackerId: string, trap: TrapInfo): Position | undefined {
    const prev = this.positions.get(trackerId);
    if (!prev) return undefined;
    const merged: Position = { ...prev, lastTrap: trap };
    this.positions.set(trackerId, merged);
    return merged;
  }

  get(trackerId: string): Position | undefined {
    return this.positions.get(trackerId);
  }

  remove(trackerId: string): void {
    this.positions.delete(trackerId);
  }

  entries(): IterableIterator<[string, Position]> {
    return this.positions.entries();
  }

  get size(): number {
    return this.positions.size;
  }
}
