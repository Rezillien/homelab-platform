# gps-tracker-common

Shared PlatformIO library for the two firmware boards in this project
([t-beam](../t-beam) and [cardputer](../cardputer)): WiFi connect and MQTT
publish to `gps-tracker-server`'s mosquitto broker.

Not a standalone project — it's consumed via a local `symlink://` dependency
in the boards' `platformio.ini`, e.g.:

```ini
lib_deps =
    knolleary/PubSubClient@^2.8
    symlink://../gps-tracker-common
```

## API

```cpp
#include <TrackerReporter.h>

TrackerConfig config = {
    .wifiSsid = WIFI_SSID,
    .wifiPassword = WIFI_PASSWORD,
    .mqttHost = MQTT_HOST,
    .mqttPort = MQTT_PORT,
    .mqttUsername = MQTT_USERNAME,
    .mqttPassword = MQTT_PASSWORD,
};
TrackerReporter reporter(config);

void setup() {
    reporter.begin();          // one bounded attempt each at WiFi + MQTT, never hangs
}

void loop() {
    reporter.loop();            // keeps WiFi/MQTT alive, pumps the MQTT client
    reporter.reportLocation(lat, lon); // publishes to trackers/{id}/location
}

// Reacting to a received LoRa config push (see gps-tracker-lora):
reporter.setTrackerId(pushed.trackerId);
reporter.setWifiCredentials(pushed.ssid, pushed.password);
bool connected = reporter.tryConnectWifi(15000); // its own bounded attempt, with a caller-chosen timeout
```

## Tracker ID

There's no `trackerId` field in `TrackerConfig` — each device resolves its
own ID at `begin()`:

- On first boot, `trackerId()` is a 4-uppercase-letter label deterministically
  derived from the device's factory MAC (e.g. `"QXVT"`), so no manual
  per-device config is needed just to get a unique, stable identity.
- `setTrackerId(id)` overrides it and persists the new value to flash (NVS),
  surviving reboots. This is the hook the Cardputer admin module uses when
  it pushes a chosen ID to a T-Beam over LoRa (see
  [gps-tracker-lora](../gps-tracker-lora)'s `LoraScanner::pushConfig()` /
  `listenAndHandle()`).

The resolved ID is used both as the MQTT client ID and as the `{id}` in the
`trackers/{id}/location` publish topic.

## WiFi credentials

Similarly, `wifiSsid`/`wifiPassword` in `TrackerConfig` are only the
*initial* values (normally `config.h`'s `WIFI_SSID`/`WIFI_PASSWORD`) —
`setWifiCredentials(ssid, password)` overrides them at runtime and persists
the new values to flash (same "tracker" NVS namespace as the tracker ID),
so a persisted config wins over `config.h` on every future `begin()`,
including after a reboot. This is what a received LoRa config push applies
on the T-Beam side. It disconnects any current WiFi session immediately (so
`loop()`'s normal reconnect logic picks up the new credentials rather than
sitting on a stale connection under the old ones) but does **not** itself
attempt to reconnect — `begin()`/`loop()`'s own retry uses a fixed internal
timeout (`kWifiConnectTimeoutMs`) not tailored to "just-applied, possibly
wrong" credentials, and doesn't report success/failure back to the caller.
For that, use `tryConnectWifi(timeoutMs)` directly with your own timeout and
its `true`/`false` return, meant specifically for reacting to a just-applied
config with real on-screen success/failure feedback (see
`t-beam/src/main.cpp`'s handling of `LoraListenEvent::kConfigReceived`).
