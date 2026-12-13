// Shared by the map (TrackerLayer) and the board table -- both need to show
// a self-updating "how long ago" string for the same underlying data
// (position timestamps, shot timestamps).
export function relativeTime(at: string, now = Date.now()): string {
  const seconds = Math.max(0, Math.floor((now - new Date(at).getTime()) / 1000));
  if (seconds < 60) return `${seconds}s ago`;
  const minutes = Math.floor(seconds / 60);
  if (minutes < 60) return `${minutes}m ago`;
  const hours = Math.floor(minutes / 60);
  return `${hours}h ago`;
}
