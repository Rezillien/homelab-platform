# GPS tracker

Live GPS tracking for outdoor events: trackers report over MQTT, the
backend scopes positions by game and team, and a web map shows them live.
Overview: [docs/gps-tracker.md](../../docs/gps-tracker.md).

> This version is being retired. A new version is in progress.

| Directory | What |
|---|---|
| [`server/`](server/) | Go backend: REST, WebSocket, MQTT ingest, SQLite |
| [`frontend/`](frontend/) | the live map and the admin and team pages |
| [`firmware/`](firmware/) | tracker and admin-device firmware (PlatformIO) |
| [`mosquitto/`](mosquitto/) | the broker's config |

```sh
make start       # released images: backend :8080, map :8081, MQTT :1883 (loopback)
make build       # the same, built from this checkout
docker compose --profile simulate up -d   # fake trackers
```

`make start` writes `.env` with a random admin password the first time;
log in to `/admin` on the map with it.
