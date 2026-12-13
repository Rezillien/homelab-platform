# gps-tracker-server

Ingests location reports from IoT GPS trackers and makes them available to
players and an operator, as a REST API and a live WebSocket feed, scoped by
**game** and **team**.

- **Ingest**: trackers report over HTTP POST, or over MQTT if you point it
  at a broker.
- **Storage**: tracker positions and fog-of-war cells are in-memory only,
  latest state per tracker — restarting the process forgets them. Game/team
  setup (names, roles, join passwords, tracker assignments) and history are
  the two things that *do* persist, in SQLite.
- **Expiry**: a tracker's pin disappears after `PIN_TTL` (default 1 hour)
  without a new report — the entry is purged from memory and a `removed`
  message is pushed over the WebSocket so connected clients drop it live.
- **One active game at a time**: an operator (admin) creates a game, which
  always starts with four fixed preset teams (Czerwony/Zielony/Niebieski/
  Żółty, each with its own color) — team registration isn't operator-
  authored, only each team's role (disabled/seeker/hider) and which
  physical trackers it carries are. Players join a team by scanning that
  team's QR code (generated on the admin page) — no accounts, no password
  for now (see `game.Team.Password`'s doc), just a signed session token
  stored in the browser.
- **Team isolation**: a team's session never receives another team's raw
  tracker positions — over the REST API or the WebSocket feed. Three game
  modes choose how much a team learns about the others: "fog of war" only
  reveals a team's movement once it draws through a shared grid cell (see
  below); "hot/cold" reveals a computed distance to the nearest opposing
  tracker, never its coordinates; "thermo" reveals even less per query --
  a yes/no within a chosen range, or closer/further between two points in
  time -- at an escalating time cost per query. This is enforced by the
  backend (see [Sessions & authorization](#sessions--authorization)
  below), not just left to the frontend to respect.

## Running

```bash
go run ./cmd/server
```

Or via Docker — see [Docker](#docker) below for the full stack.

Config is via environment variables, all optional:

| Var                | Default                    | Purpose                                             |
|---------------------|-----------------------------|-----------------------------------------------------|
| `PORT`             | `8080`                     | HTTP port                                            |
| `INGEST_TOKEN`     | (none)                     | If set, `POST .../location` requires `Authorization: Bearer <token>` |
| `PIN_TTL`          | `1h`                       | How long a tracker's pin survives without a new report, as a Go duration (e.g. `30m`, `1h`). `0` disables expiry. |
| `HISTORY_DB_PATH`  | `./data/history.db`        | SQLite file for the position/status/shot/fog event log |
| `GAME_DB_PATH`     | `./data/game.db`           | SQLite file for the current game/teams config       |
| `SESSION_SECRET`   | generated, logged on start | HMAC key signing admin/team session tokens. Set it explicitly to keep sessions valid across restarts. |
| `ADMIN_PASSWORD`   | generated, not logged      | Password for `POST /api/v1/admin/login`. Unset, nobody knows it, so set it. |
| `MQTT_BROKER_URL`  | (none)                     | e.g. `tcp://localhost:1883`. If unset, MQTT ingest is disabled |
| `MQTT_TOPIC`       | `trackers/+/location`      | Topic pattern to subscribe to for position reports    |
| `MQTT_SHOT_TOPIC`  | `trackers/+/shot`          | Topic pattern to subscribe to for shot reports. Empty string disables this subscription (position ingest is unaffected) |
| `MQTT_CLIENT_ID`   | `gps-tracker-server`       |                                                       |
| `MQTT_USERNAME`    | (none)                     |                                                       |
| `MQTT_PASSWORD`    | (none)                     |                                                       |

If `SESSION_SECRET`/`ADMIN_PASSWORD` aren't set, the server generates a
random value so it still starts, and never logs it (logs get shipped and
kept). Every restart then invalidates every session, and the admin login is
unusable, so set both. `make start` writes random ones to `.env` for the
local stack; the chart takes them from a sops Secret.

## Sessions & authorization

There's no username/login system for players — a **team session token** is
what a browser gets back from `POST /api/v1/game/join` after supplying a
team's shared password, and it's what every subsequent request from that
browser proves it's "on team X". An **admin session token** is the same
idea for the operator, from `POST /api/v1/admin/login`. Both are
HMAC-signed, expire after 12 hours, and are sent as `Authorization: Bearer
<token>` (or `?token=` for the WebSocket, since a browser can't set custom
headers on a WS upgrade request).

What each session can do:

- **Admin**: full access — game CRUD, per-team role/tracker assignment,
  every tracker's raw position and history, trigger-shot/trigger-buzz on
  any tracker, a manual draw-start/draw-stop override on any tracker
  (players can't toggle this themselves anymore — see below), reset the
  fog grid.
- **Team**: `GET /api/v1/game/state`, `/hotcold`, and the `/thermo/*`
  routes (scoped to its own team), trigger-shot/trigger-buzz only on
  trackers *that team owns*, and the fog grid (`GET /api/v1/grid/cells`,
  visible to the whole game by design).
- **Nobody** (no session): `POST /api/v1/trackers/{id}/location` (trackers
  authenticate via `INGEST_TOKEN` instead, if configured), `GET
  /api/v1/game/join/{id}` (public team name/role preview), `POST
  /api/v1/game/join`.

`GET /api/v1/trackers[/…]` (every tracker's raw, unscoped position) is
**admin-only** — this used to be open to anyone, but that would let a team
just bypass the whole point of hot/cold, thermo, or fog-of-war by reading
exact enemy coordinates straight off this endpoint. The WebSocket feed enforces
the same boundary for live updates: see [Live updates](#live-updates)
below.

## HTTP API

### Report a position (from a tracker)

```
POST /api/v1/trackers/{id}/location
Content-Type: application/json

{
  "lat": 52.2297,
  "lon": 21.0122,
  "alt": 110,       // optional
  "speed": 3.2,     // optional, m/s
  "heading": 90,    // optional, degrees
  "timestamp": "2026-08-03T12:00:00Z",  // optional, defaults to server receive time
  "team": "czerwony"  // optional device-side hint, see below
}
```

`team`, if given, must be one of the four preset team IDs
(`czerwony`/`zielony`/`niebieski`/`zolty`). The tracker is auto-assigned to
that team the moment it's *first* seen unassigned in the current game --
a hint never overrides an existing assignment (e.g. one made from the
admin dashboard), and an unrecognized/empty value is silently ignored
rather than rejecting the report (see `game.Store.AutoAssignIfUnassigned`).
Set on a T-Beam tracker via a Cardputer LoRa config push (the
`../gps-tracker` repo, not this one) -- see that repo's `t-beam` and
`cardputer` READMEs.

If `INGEST_TOKEN` is set, add `Authorization: Bearer <token>`.

```bash
curl -X POST localhost:8080/api/v1/trackers/tracker-1/location \
  -H 'Content-Type: application/json' \
  -d '{"lat": 52.2297, "lon": 21.0122}'
```

### Query positions (admin-only)

```bash
curl -H 'Authorization: Bearer <admin-token>' localhost:8080/api/v1/trackers
curl -H 'Authorization: Bearer <admin-token>' localhost:8080/api/v1/trackers/tracker-1
curl -H 'Authorization: Bearer <admin-token>' localhost:8080/api/v1/trackers/tracker-1/history
curl -H 'Authorization: Bearer <admin-token>' localhost:8080/api/v1/trackers/tracker-1/status-events
curl -H 'Authorization: Bearer <admin-token>' localhost:8080/api/v1/trackers/tracker-1/shots
```

Each tracker also carries `lastShot`/`lastTrap` (omitted if it's never
happened):

```json
{"trackerId": "tracker-1", "lat": 52.2297, "lon": 21.0122, "timestamp": "...",
 "lastShot": {"shooterId": "tracker-2", "at": "2026-08-09T12:00:00Z"}}
```

### Admin: game & team setup

All under `Authorization: Bearer <admin-token>` except login itself.

```
POST   /api/v1/admin/login                                {password} -> {token}
POST   /api/v1/admin/games                                 {name, mode: "fog"|"hotcold"|"thermo"} — replaces the current game
GET    /api/v1/admin/games/current
POST   /api/v1/admin/games/current/start
POST   /api/v1/admin/games/current/end
PUT    /api/v1/admin/games/current/teams/{id}               {role}  -- role: "disabled"|"seeker"|"hider"
POST   /api/v1/admin/games/current/teams/{id}/trackers      {trackerId}
DELETE /api/v1/admin/games/current/teams/{id}/trackers/{trackerId}
```

The team roster itself isn't editable — every game starts with the same
four preset teams (see `game.presetTeams`); `{id}` is one of `czerwony`,
`zielony`, `niebieski`, `zolty`.

### Join a team (public)

```
GET  /api/v1/game/join/{teamId}      -> {gameName, teamName, color, role}  (no password needed)
POST /api/v1/game/join               {teamId, password} -> {token, teamId, teamName, color, role, gameName, mode}
```

`password` is currently ignored either way — no preset team has one set
(see `game.Team.Password`'s doc) — but the field stays in the request/join
UI so a per-team password can be reintroduced without a wire format change.

### Team-scoped gameplay reads

Under `Authorization: Bearer <team-token>` (team sessions only — despite
what this section used to say, `requireTeamSession` doesn't accept an
admin token):

```
GET  /api/v1/game/state          -> {gameName, mode, status, teamName, color, role, trackers: [...own team's positions]}
GET  /api/v1/game/hotcold        -> {hasSignal, distanceMeters}  -- only valid when mode is "hotcold"
GET  /api/v1/game/thermo/state   -> {elapsedSeconds, thermoActive}  -- only valid when mode is "thermo"
POST /api/v1/game/thermo/range   {rangeMeters} -> {inRange, elapsedSeconds}
POST /api/v1/game/thermo/start   -> {elapsedSeconds}
POST /api/v1/game/thermo/stop    -> {closer, elapsedSeconds}
```

`hotcold` never returns the opposing tracker's coordinates — only the
computed distance to the nearest one, rounded to the meter.

`thermo` is the same "reveal a signal, not a position" idea via two
different queries instead of one: `range` answers yes/no whether the
nearest opponent is within a distance the team picks; `thermometer`
(`start` then, after moving, `stop`) compares the nearest-opponent
distance at two points in time and answers only closer/further, never a
number. Every *completed* query — a range check, or a `stop` (`start`
alone is free) — adds to `elapsedSeconds`: 30s for the team's first query
ever, 60s for the second, 90s for the third, and so on
(`thermo.PenaltyStepSeconds`), on top of real time since the team's own
first query — each team's clock starts at its own first thermometer/radar
use, not when the game does, and is a single server-side value shared by
every member's device (not counted locally by any one of them). There's
no win/catch condition yet — `elapsedSeconds` is purely a displayed "how
long this has taken so far" stat; see `internal/thermo`.

### Shots (MQTT only — there's no HTTP ingest endpoint for this)

A tracker reports getting shot by publishing to `MQTT_SHOT_TOPIC`
(`trackers/<id>/shot`, `<id>` is the *victim*):

```json
{"shooterId": "tracker-2"}
```

`SetShot()` records it against the victim's entry in the in-memory store
(creating a placeholder entry if the victim hasn't reported a position
yet) without touching its position, and it's persisted to the `shot_events`
table in the history DB — query it with `GET
/api/v1/trackers/{id}/shots` (admin-only, `?since=` works the same as the
position/status-event history endpoints above).

### Trigger a shot remotely (for LoRa range testing)

```
POST /api/v1/trackers/{id}/trigger-shot
```

Asks tracker `{id}` to fire its own shot right now, over LoRa — meant for
on-demand range testing, not part of normal gameplay. Requires MQTT to be
configured (`MQTT_BROKER_URL`) — the server has no other channel to reach a
tracker — and returns `503` if it isn't. Requires an admin session, or a
team session that owns `{id}`. `202 Accepted` here only means the MQTT
command was published successfully; it doesn't mean the tracker received it
or that its resulting LoRa broadcast reached anyone (no reply exists to
confirm either). Whether the shot actually landed shows up later, if at
all, as an ordinary `shot` event from whichever device actually heard it —
that's the real signal to watch when testing range, not this endpoint's
response.

```bash
curl -X POST -H 'Authorization: Bearer <token>' localhost:8080/api/v1/trackers/tracker-1/trigger-shot
```

### Buzz a tracker remotely

```
POST /api/v1/trackers/{id}/trigger-buzz
```

Asks tracker `{id}` to sound its onboard buzzer right now — for locating a
tracker or getting its holder's attention, unrelated to gameplay (see the
"Buzz a tracker" panel on the admin page in
gps-tracker-frontend). Same requirements,
authorization, and fire-and-forget semantics as `trigger-shot` above.

### Fog of war: drawing mode

```
POST /api/v1/trackers/{id}/draw/start   -- admin only
POST /api/v1/trackers/{id}/draw/stop    -- admin only
GET  /api/v1/grid/cells      -> {cells: [...], drawers: [...]}   -- any admin or team session
POST /api/v1/grid/reset                                          -- admin only
```

Manually puts/takes a tracker out of "drawing mode" -- rarely needed now
that drawing is role-driven: a hider-role tracker claims cells
automatically as it moves, a non-hider never does, regardless of this flag
(see `fog.Store.Apply`'s doc). Kept as an admin-only override for edge
cases; players can no longer toggle it themselves.

### Live updates

Connect a WebSocket client to `ws://localhost:8080/ws?token=<session-token>`
— an admin or team token is required to connect at all. Every ingested
position (from HTTP or MQTT) is pushed as:

```json
{"type": "position", "data": {"trackerId": "tracker-1", "lat": 52.2297, "lon": 21.0122, "timestamp": "..."}}
```

**A team session only receives `position` messages for trackers its own
team owns** — an admin session receives every tracker's. This is enforced
server-side (`internal/api/hub.go`'s `visible()`), not left to the client
to filter, so a team can't just read another team's raw coordinates off an
open WebSocket connection. Every other message type
(`removed`/`shot`/`cell-drawn`/`trapped`/`draw-mode`/`grid-reset`) is
broadcast to everyone in the game, since none of them carry a tracker's
raw, unbucketed coordinates:

```json
{"type": "removed", "data": {"trackerId": "tracker-1"}}
{"type": "shot", "data": {"trackerId": "tracker-1", "shooterId": "tracker-2", "at": "..."}}
{"type": "cell-drawn", "data": {"row": 12, "col": -4, "ownerId": "tracker-1", "at": "..."}}
{"type": "trapped", "data": {"trackerId": "tracker-2", "ownerId": "tracker-1", "row": 12, "col": -4, "at": "..."}}
{"type": "draw-mode", "data": {"trackerId": "tracker-1", "drawing": true}}
{"type": "grid-reset", "data": {}}
```

## MQTT ingest

If your trackers publish over MQTT instead of HTTP, set `MQTT_BROKER_URL` and
have them publish positions to `trackers/<id>/location` with the same JSON
body as the HTTP endpoint (minus `trackerId`, which comes from the topic),
and shot reports to `trackers/<id>/shot` — see "Shots" above. There's no
HTTP equivalent for either of those; MQTT is the only tracker→server
ingest path for both message types right now.

The `trigger-shot` and `trigger-buzz` HTTP endpoints above run the opposite
direction — server→tracker, not ingest — by publishing to
`trackers/<id>/trigger-shot` and `trackers/<id>/trigger-buzz` respectively,
which a tracker subscribes to for itself. These are the only things in this
project that flow that way; everything else a tracker does is either
publish (positions, shots) or doesn't touch MQTT at all.

## Simulating trackers without hardware

```bash
go run ./cmd/simulate -ids tracker-1,tracker-2,tracker-3
```

Posts a slow random walk for each ID to the running server, so you can build
the game client before real trackers are wired up. Pass `-server` and
`-token` to match your server's config.

## Tests and smoke check

```bash
go test ./...
SMOKE_ADMIN_PASSWORD=<pw> SMOKE_INGEST_TOKEN=<token> make smoke BASE_URL=https://gps.home.example.com   # from the repo root
```

`go test` runs unit tests (session tokens, tracker store, history, MQTT
topics) and HTTP/WebSocket tests against `api.NewRouter`: admin routes
reject non-admins, ingest honours `INGEST_TOKEN`, and a team only ever
sees its own trackers. CI fails if `internal/` loses
its tests.

`make smoke` (`cmd/smoke`) checks a running deployment without changing
it: admin login, a position POSTed for a throwaway `smoke-<time>` tracker
(on no team, so players never see it; admins see it until `PIN_TTL`), and
that position read back over REST and the WebSocket. It exits non-zero on
the first failure. Credentials come from the environment only, never argv.
Leave `SMOKE_INGEST_TOKEN` unset if the server has no `INGEST_TOKEN`.

## Preflight check (local stack only)

```bash
make start && make preflight
```

`cmd/preflight` exercises a **local** stack end to end (admin login,
game/team setup, tracker ingest, the join flow, the WebSocket feed). It
creates a real game named "Preflight Check \<timestamp\>", which replaces
whatever game existed, so it refuses any `-server` that isn't on loopback.
The old `make preflight-prod` ran it against production and
wiped the live roster; it's gone.

**To check a deployment that is in use, run `make smoke`** (above). It
creates no game and changes no team, role or roster. Its only trace is the
throwaway tracker `smoke-<unix time>`, which belongs to no team, so players
never see it. Admins see its pin until `PIN_TTL` expires it, and its
positions stay in the history like any tracker's. A test
(`cmd/smoke/main_test.go`) runs smoke against a started game and checks
that the game ID, status, lifecycle times, roles and tracker assignments are
unchanged, in memory and on disk.

## Docker

From the repo root (parent of this directory and `gps-tracker-frontend`):

```bash
make start                             # writes .env (random admin password), then compose up
                                       # backend 127.0.0.1:8080, frontend :8081, MQTT :1883
docker compose --profile simulate up    # also runs 3 fake trackers
```

The `Dockerfile` here has two build targets: `server` (default) and
`simulate` (the traffic generator, containerized). `docker-compose.yml`
builds both from the same image.

Everything binds to loopback. For real trackers on the LAN,
`BIND_ADDR=0.0.0.0 make start`, after setting `INGEST_TOKEN` and reading
`mosquitto/mosquitto.conf` (the broker is anonymous).

## Project layout

```
cmd/server        — the service entrypoint
cmd/simulate      — fake-tracker traffic generator for local testing
cmd/preflight     — destructive end-to-end check of a local stack (loopback only)
cmd/smoke         — read-mostly deployment check behind `make smoke`
internal/tracker  — Position/ShotInfo/TrapInfo models + in-memory store
internal/api      — HTTP handlers, router, WebSocket hub, session middleware
internal/game     — game/team config (SQLite-backed) + session tokens
internal/mqtt     — MQTT ingest (positions + shot reports)
internal/fog      — fog-of-war "trap the path" grid state
internal/thermo   — range/thermometer mode's per-team query state
internal/history  — SQLite-backed position/status/shot/fog event log
```
