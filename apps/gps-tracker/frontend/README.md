# gps-tracker-frontend

Six pages against gps-tracker-server's REST API
(initial state) and WebSocket feed (live updates), split into two worlds:

- **Admin/spectator** (`/`, `/board`, `/fog`, `/admin`) — everything, every
  tracker, unscoped. Gated behind an admin login (`/admin`); the map,
  board, and fog pages redirect there if there's no admin session in
  `localStorage`.
- **Player** (`/join`, `/team`) — one team's own view. A player reaches
  `/join?team=<id>` from that team's QR code (shown on `/admin`), enters
  the team's shared password, and lands on `/team`, which renders
  differently depending on the active game's mode:
  - **`fog`**: a map showing only that team's own tracker(s), with the same
    "trap the path" drawing controls the old standalone fog page had —
    click your tracker's pin to start/stop drawing, claimed cells and traps
    are visible to everyone in the game.
  - **`hotcold`**: no map at all — just a gauge showing distance to the
    nearest opposing-team tracker, banded into Freezing/Cold/Warm/Hot/
    Burning. The backend never sends this page an opposing tracker's actual
    coordinates, only the derived distance (see the backend README's
    Sessions & authorization).

There's no username/account system — a browser is "on team X" (or "the
admin") purely by holding a signed session token in `localStorage`
(`team_token` / `admin_token`), issued by the backend after a successful
join/login.

Every live-data page keeps its state the same way regardless of which one
it is (`TrackerState` in `src/trackerState.ts`, shared so the "merge a live
shot/trap event into the last-known position" logic — a real correctness
detail, not just formatting — can't drift between pages). The map (both the
admin one and `/team`'s fog view) also has an extensible draw engine
(`src/map/engine.ts`) for placing arbitrary objects on the map by
coordinate — the intended home for powerups later; a click-to-spawn test
marker on the admin map currently exercises it.

**Click a tracker's pin (map/team fog view) or its Fire button (board) to
make that actual T-Beam fire a real LoRa shot** (`api/client.ts`'s
`triggerShot()` → the backend's `POST .../trigger-shot`, see its README) —
for on-demand LoRa range testing, not gameplay: walk two devices apart and
trigger one to see whether the other still hears it.

## Pages

- **`/` — admin map.** `src/main.ts`, `src/map/`. Leaflet, one marker per
  tracker, every team. Admin-only.
- **`/board` — admin table.** `src/board.ts`. One row per tracker — the
  same live data as the map, easier to scan at a glance. Admin-only.
- **`/fog` — admin fog-of-war view.** `src/fog.ts`. Every tracker's fog
  trail and traps, and the ability to toggle drawing mode / reset the
  board for any tracker regardless of team. Admin-only; a team's own,
  scoped fog controls live at `/team` instead.
- **`/admin` — game & team setup.** `src/admin.ts`. Password login, then:
  create a game (name + mode), add/remove teams (name, role, join
  password, tracker assignment), see each team's QR code + join link,
  start/end the game, and buzz any tracker.
- **`/join` — team join.** `src/join.ts`. Reads `?team=<id>` from the QR
  code's URL, shows the team/game name, takes the password, and on success
  stores a team session token and redirects to `/team`.
- **`/team` — a player's own team view.** `src/team.ts`. Redirects to
  `/join` if there's no stored (or a since-expired) team session. Renders
  the fog or hot/cold UI described above depending on the game's mode.

Rows/pins disappear the same way everywhere: the backend's `removed` event
(e.g. after `PIN_TTL` of inactivity) — there's no separate "offline" state
to show, a tracker is either present or it isn't.

## Multi-page build

Each page above is a separate Vite entry point (see `vite.config.ts`'s
`build.rollupOptions.input`), each with its own JS/CSS bundle — not a
client-side router serving all of them from one page. `vite` (the dev
server) serves any `.html` file it finds without extra config, but a
production `vite build` only emits `index.html` unless every entry is
listed explicitly, which is what that config block is for. nginx maps each
clean URL (no `.html`) to its file with a `location = /admin { try_files
/admin.html =404; }`-style block in both `nginx.conf` and
`nginx.prod.conf` — see the latter for how `/join`/`/team` are additionally
carved out of the site-wide Basic Auth that gates every other route there
(a player reaches those via their team's password, not the operator's
shared login).

## Running locally

```bash
npm install
npm run dev
```

Vite proxies `/api` and `/ws` to `http://localhost:8080` (see
`vite.config.ts`), so the backend must be running there — see the backend
README for `go run ./cmd/server`, or use `docker compose up` from the repo
root to run everything together.

On first run: go to `/admin`, log in with the `ADMIN_PASSWORD` the backend
logged on startup (or whatever you set it to), create a game, add a team or
two, assign trackers (real or from `go run ./cmd/simulate`, see the backend
README), and open each team's join link.

## Project layout

```
index.html / board.html / fog.html   — admin/spectator page entries
admin.html / join.html / team.html   — admin setup + player page entries
src/api/client.ts   — REST client (attaches whichever session token this
                       browser holds -- team or admin -- to every call)
src/api/socket.ts   — reconnecting WebSocket client; connect(token) is
                       required now (see the backend README's ?token=)
src/map/            — Leaflet setup, tracker marker layer, draw engine
src/trackerState.ts — shared "latest known Position per tracker" model,
                    used by every page so shot/trap-merging logic can't drift
src/fogGrid.ts       — cell-key/bounds math, mirrors internal/fog/fog.go
src/hotcold.ts       — distance -> label/color bands for /team's hot/cold gauge
src/util/time.ts     — relativeTime(), shared "Ns ago" formatting
src/types.ts         — TS types mirroring the Go backend's JSON shapes
src/main.ts / board.ts / fog.ts / admin.ts / join.ts / team.ts
                    — per-page entry scripts
```

## Docker

Built via the multi-stage `Dockerfile` (Vite build → static files served by
nginx, which proxies `/api` and `/ws` to the `backend` container — see
`nginx.conf`). Normally run through the root `docker-compose.yml` rather than
standalone, since it depends on the backend being reachable at `backend:8080`.
