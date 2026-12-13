# GPS tracker

GPS tracking for live outdoor events: hardware trackers carried by players
report their position, a backend scopes positions by game and team, and a
web map shows them live.

> This version is being retired. A new version is in progress and will
> replace it here.

## Components

| Component | Path | Tech |
|---|---|---|
| Tracker firmware | [`apps/gps-tracker/firmware/t-beam/`](../apps/gps-tracker/firmware/t-beam/) | C++, PlatformIO, ESP32-S3 (LILYGO T-Beam): GNSS, Wi-Fi, MQTT |
| Admin device firmware | [`apps/gps-tracker/firmware/cardputer/`](../apps/gps-tracker/firmware/cardputer/) | M5Stack Cardputer with LoRa: builds a tracker's config on its keyboard and pushes it over LoRa |
| Shared libraries | [`apps/gps-tracker/firmware/`](../apps/gps-tracker/firmware/) | MQTT reporter; encrypted LoRa discovery and config push (RadioLib, SX1262) |
| Backend | [`apps/gps-tracker/server/`](../apps/gps-tracker/server/) | Go: REST, WebSocket hub, MQTT ingest, SQLite |
| Frontend | [`apps/gps-tracker/frontend/`](../apps/gps-tracker/frontend/) | TypeScript, Vite, Leaflet, nginx |
| Charts | [`platform/charts/`](../platform/charts/) `gps-tracker-*` | server, frontend, Mosquitto, Postgres, Redis |

## Data flow

```mermaid
sequenceDiagram
    participant T as Tracker
    participant M as Mosquitto
    participant S as Server
    participant B as Browser
    T->>M: trackers/<id>/location
    M->>S: subscription trackers/+/location
    S->>S: latest position in memory, history to SQLite
    S->>B: WebSocket, only to sessions allowed to see <id>
```

An admin sees every tracker; a team sees only its own. The filter is in the
WebSocket hub, and a test fails the build if it's bypassed.

## Try it

```sh
cd apps/gps-tracker
make start          # backend :8080, frontend :8081, MQTT :1883, loopback only
docker compose --profile simulate up -d   # fake trackers, no hardware needed
```

The firmware ships with placeholder connection settings and an all-zero
LoRa key: set your own in each board's `config.h` before flashing.
