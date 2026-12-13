// Infinimap, the GPU map game, runs in the homelab; this site runs
// on the edge VM and stays up without it. The status check reads the map's
// public /api/config (it allows any origin). When the homelab is down the
// edge answers with a 502 that has no CORS header, so the fetch fails and
// the page shows the offline state.

export const MAP_URL = 'https://map.kazior.dev';

export type MapStatus =
	| { state: 'checking' }
	| { state: 'live'; cells: number; restingMinutes: number }
	| { state: 'offline' };

interface Config {
	cells?: unknown;
	resting_s?: unknown;
}

export async function checkMap(timeoutMs = 6000): Promise<MapStatus> {
	try {
		const res = await fetch(`${MAP_URL}/api/config`, {
			signal: AbortSignal.timeout(timeoutMs),
			cache: 'no-store',
			credentials: 'omit',
			referrerPolicy: 'no-referrer'
		});
		if (!res.ok) return { state: 'offline' };
		const c = (await res.json()) as Config;
		const cells = typeof c.cells === 'number' ? c.cells : 0;
		const resting = typeof c.resting_s === 'number' ? c.resting_s : 0;
		return { state: 'live', cells, restingMinutes: Math.ceil(resting / 60) };
	} catch {
		return { state: 'offline' };
	}
}
