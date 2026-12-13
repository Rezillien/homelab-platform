# gps-tracker

Firmware for the LILYGO T-Beam Supreme (ESP32-S3), the GPS tracker board in
this project. A second board, a Cardputer Adv with a CAP LoRa 1262 module,
distributes per-device WiFi/tracker-ID config to this board over LoRa —
see "Receiving a pushed config" below.

## Current stage

Connects to WiFi (either `Config.h`'s hardcoded network, or one pushed over
LoRa from the Cardputer admin module — see "Receiving a pushed config"
below) and publishes real GPS fixes from the onboard GNSS module over MQTT
to gps-tracker-server's mosquitto broker on an
interval — see "GPS" below.

This is a standalone project: unlike `t-beam` (its predecessor), it doesn't
depend on `gps-tracker-common`/`gps-tracker-lora` — those sources are
vendored directly into `src/network` and `src/lora` as this project's own
copies, so it builds and evolves independently of `cardputer`, which still
uses the shared libraries. See "Layout" below for the full directory
breakdown.

## Setup

1. Edit `src/configManagement/Config.h`:
   - `WIFI_SSID` / `WIFI_PASSWORD` — this device's hotspot. Each T-Beam is
     expected to join a different hotspot, so this file is per-device.
   - `MQTT_HOST` / `MQTT_PORT` / `MQTT_USERNAME` / `MQTT_PASSWORD` — the
     mosquitto broker. Set the host and credentials of your own broker.

   These, plus `REPORT_INTERVAL_MS` and `LORA_TX_POWER_DBM`, are only
   *first-boot defaults* — `ConfigStore` (`src/configManagement`) persists
   whatever's actually in effect to NVS, and that wins over `Config.h` on
   every later boot. There's no `TRACKER_ID` to set either — each device
   generates a 4-letter label from its own MAC on first boot (see
   `trackerLabelFromMac()` in `src/configManagement/ConfigStore.cpp`).
   Applying a new value at runtime (e.g. a LoRa config push) goes through
   `ConfigStore::update()`, not this file — see "Runtime config" below.
   - `LORA_FREQUENCY_MHZ` / `LORA_SHARED_KEY` / `LORA_DUTY_CYCLE_PERCENT` —
     unlike the above, these are compile-time-only, always (never loaded
     into `ConfigStore`, never NVS-overridable) — must be identical on every
     device (T-Beam and Cardputer) that should discover each other.
     `LORA_FREQUENCY_MHZ` and `LORA_DUTY_CYCLE_PERCENT` are also a matched
     regulatory pair, not independent settings — see
     [gps-tracker-lora](../gps-tracker-lora)'s "Regulatory compliance"
     section before changing either one.
2. Build and flash:
   ```bash
   pio run -t upload
   ```
3. Watch logs:
   ```bash
   pio device monitor
   ```

## LoRa discovery

`loop()` calls `LoraScanner::listenAndHandle()` every iteration: if the
Cardputer admin module broadcasts an encrypted poll, this T-Beam replies with
its tracker ID after a random backoff and a channel-activity check, and
(configurably, see `LORA_RESPONSE_RETRIES` in `Config.h`) a few extra
duplicate replies for redundancy. It never initiates a scan itself right now
— see [gps-tracker-lora](../gps-tracker-lora) for the full protocol,
including why the backoff/CAD/retransmission exist and why that's a matter
of which function gets called, not a one-way limitation.

**The onboard LoRa radio needs its power rail turned on before it'll do
anything.** The T-Beam Supreme's SX1262 is powered through the AXP2101 PMU's
`ALDO3` channel, which is off at reset — `setupPower()` (`src/power/PowerInit.cpp`)
enables it over I2C (on `Wire1`, the PMU's own bus) before `LoraRadio::begin()`
runs. Skip this and RadioLib's `begin()`/`transmit()` will still happily
report success (they're only talking to the chip's digital/SPI interface),
while the RF section has no power and nothing actually goes over the air —
this cost real debugging time to track down, since every log looked clean.

**Transmit power is config-driven, not hardcoded.** `main.cpp` calls
`loraRadio.setOutputPower(...)` right after `begin()`, using
`ConfigStore::instance().snapshot().loraTxPowerDbm` (default 22 dBm, see
`Config.h`'s `LORA_TX_POWER_DBM`) — `begin()` itself just leaves RadioLib at
its own 10 dBm default until that call. (An earlier version of this radio
wrapper had a comment arguing for 22 dBm right above a `begin()` call that
still hardcoded 10 — routing power through config here fixed that mismatch
as a side effect.)

## Network task

WiFi connect/reconnect and MQTT connect/publish (`TrackerReporter::begin()`/
`loop()`/`reportLocation()`) run on their own FreeRTOS task, started from
`setup()` via `startNetworkTask()` (`src/network/NetworkTask.h`/`.cpp`) and
pinned to core 0 — the same core the WiFi/BT stack's own internal tasks
already run on. `loop()` above (LoRa listening, GPS, the status display)
stays on core 1, Arduino's default `loopTask` core.

This exists because `TrackerReporter::loop()`'s WiFi/MQTT retries are bounded
but not fast — up to ~30s combined when both are down (15s WiFi +
15s MQTT, see `TrackerReporter.cpp`'s `kWifiConnectTimeoutMs`/
`kMqttConnectTimeoutMs`). With everything on one task, that ~30s came
directly out of how often `listenAndHandle()` got called: LoRa listening
only happened *between* those retries, not during them — a real (if
unintentional) window where the radio simply wasn't listening at all, not
just delayed. Splitting the two onto separate cores means a stuck WiFi
connection no longer costs LoRa anything; `loop()` calls `listenAndHandle()`
back-to-back regardless of what the network task is doing.

Since the two tasks now run concurrently, a few things that used to be
implicitly single-threaded needed explicit synchronization:

- **`TrackerReporter::trackerId()`** returns a copy taken under an internal
  mutex rather than a plain reference — `loop()` reads it on every
  `listenAndHandle()` call (core 1) while the network task can rewrite it
  via `applyConfig()` when a config change lands (core 0).
- **`TrackerReporter::isMqttConnected()`** reads an `std::atomic<bool>` that
  `loop()` updates once per iteration, rather than calling into
  `mqttClient_` (PubSubClient, not itself safe to touch from a second task)
  directly.
- **GPS fix data** crosses via a mutex-protected snapshot instead of the
  network task reading `TinyGPSPlus` directly: `loop()` calls
  `publishGpsFix()` (`GpsReader.h`) right after each `pumpGps()`, and the
  network task calls `getGpsFix()` on its own `reportIntervalMs` timer (from
  `ConfigStore`) to decide what (if anything) to publish. `hasGpsFix()`/
  `gpsLatitude()`/`gpsLongitude()` are unchanged and still used directly by
  the status display, which stays on the same task that calls `pumpGps()`.
- **Runtime config** (trackerId, WiFi/MQTT settings, report interval, LoRa
  TX power, and which gps-tracker-server preset team -- "czerwony"/
  "zielony"/"niebieski"/"zolty" -- this tracker reports itself as, sent
  with every position report and used by the backend to auto-assign it on
  first sight; see gps-tracker-server's README for the ingest side) is
  owned by `ConfigStore` (`src/configManagement`), which is
  built for exactly this kind of cross-task access: any task can call
  `snapshot()` concurrently (a read lock any number of readers can hold at
  once), while `update()` takes an exclusive write lock so a config change
  from one task is never applied half-written to a reader on another. Both
  the LoRa task (via `applyConfigPush()`, see "Receiving a pushed config"
  below) and the network task itself write through `ConfigStore` — neither
  needs its own locking. See `src/configManagement/RwLock.h` for the lock
  itself.

Nothing else needed changing: the LoRa radio (SPI) is only ever touched from
`loop()`'s task, and WiFi/MQTT are only ever touched from the network task's
— each resource has exactly one owning task, which is what keeps this from
needing a larger set of locks.

## GPS

The onboard u-blox GNSS module talks NMEA over UART (`Serial1`, pins from
`tbeam-s3-core`'s `variant.h`: `GPS_RX_PIN=9`/`GPS_TX_PIN=8` at 9600 baud,
same as Meshtastic's default `GPS_BAUDRATE` for this board), parsed by
[TinyGPSPlus](https://github.com/mikalhart/TinyGPSPlus) in
`src/gps/GpsReader.h`/`.cpp`. This is a much smaller dependency than
Meshtastic's own GPS driver (UBX binary protocol, auto-baud detection,
sleep/wake) — the standard, lightweight choice for a scaffold that just
needs a lat/lon, not the full feature set. Like the LoRa radio and OLED, the
module's power rail (AXP2101 `ALDO4`, "gnss module" per
`src/power/PowerInit.cpp`) has to be on before it'll transmit anything,
which `setupPower()` already handles; unlike those two, there's no I2C/SPI
handshake to get wrong here — UART bytes either show up or they don't, so
this peripheral didn't have that class of bug.

`loop()` calls `pumpGps()` (drains whatever NMEA bytes are currently
buffered into the parser) at the top of every iteration, and again right
before the long-blocking `listenAndHandle()` call. That's more than
cosmetic: `LoraScanner::listenAndHandle()` can block for up to ~2000ms per
call (see "Receiving a pushed config" below for why), during which nothing
reads the GPS UART — at 9600 baud a single second's worth of NMEA output
(GGA+RMC+GSV+...) can be several hundred bytes, so `setupGps()` sizes
`Serial1`'s RX buffer to 2048 bytes (HardwareSerial's default is 256)
specifically so a long LoRa listen can't silently overflow it and drop
bytes — and therefore whole sentences — mid-fix.

Every `reportIntervalMs` (`ConfigStore`-backed, `REPORT_INTERVAL_MS` in
`Config.h` by default — see "Runtime config" in "Network task" above), the
network task publishes the latest `getGpsFix()` snapshot **only if its
`hasFix` is true**
(a valid fix reported within the last 5s as of the `loop()` iteration that
last called `publishGpsFix()`) — skipping the publish and logging the
current satellite count otherwise, rather than sending a stale or `(0,0)`
position.
A cold-start fix can take up to a couple of minutes outdoors (longer or
never, indoors) — the status screen's `GPS:` line shows `searching (Nsat)`
in the meantime so it's obvious whether the module is seeing any satellites
at all versus not receiving anything yet.

## Sleep

The physical PWR button puts the board into light sleep — `loop()` checks
`wasSleepButtonPressed()` (`src/power/PowerInit.h`/`.cpp`) first, before
anything else that iteration might do, and calls `SleepControl.h`'s `enterLightSleep()` on
a press, which shows a "Sleeping... Press PWR to wake" screen and blocks
until the same button is pressed again.

That button isn't a plain GPIO — it's wired to the AXP2101 PMU's dedicated
power-key (PEK) input, which distinguishes short vs. long presses and
reports them as I2C-readable IRQ flags rather than a plain digital level.
`setupPower()` enables only `XPOWERS_AXP2101_PKEY_SHORT_IRQ`;
`wasSleepButtonPressed()` polls it via `getIrqStatus()`/
`isPekeyShortPressIrq()` each call (clearing the flag as it reads it, so
it's edge-triggered) — the same "poll over I2C rather than trust the IRQ
pin's raw edge" approach Meshtastic's own `Power::runOnce()` uses, to avoid
false wakes.

**Light sleep, not deep sleep — and this isn't an arbitrary choice.**
ESP32-S3's deep-sleep GPIO wake sources (`ext0`/`ext1`) only work on
RTC-capable pins, GPIO 0-21; the PMU's shared IRQ line (`PMU_IRQ` in
Meshtastic's `variant.h`) is **GPIO40**, outside that range. Deep sleep
could never be woken by this button at all on this chip — only light
sleep's `gpio_wakeup_enable()`, which isn't restricted to the RTC-IO
subset, can. This is also why Meshtastic itself uses light sleep for its
own regular power-saving cycle on T-Beam-family boards; it reserves true
deep sleep there for a full `PMU->shutdown()` (a harder power-off that
cuts battery output entirely and can only be recovered with a cold boot —
not a resume, and not implemented here).

WiFi is disabled before sleeping (Espressif's own docs require this for
light sleep) and simply left off on wake — `TrackerReporter::loop()`'s
existing "reconnect if not connected" logic brings it back with no special
handling needed here. LoRa and GPS are untouched: not put to sleep
themselves, and not guaranteed to behave correctly *during* the sleep
window (e.g. any GPS bytes or LoRa packets arriving while asleep are lost),
but both resume normally afterward — the same class of gap already accepted
elsewhere for a long blocking call (see "GPS" above).

## Receiving a pushed config

The same `listenAndHandle()` call in `loop()` also handles the other message
type `cardputer` can send: a config push (its "Scan for trackers → select a
device → pick a config" flow, see `cardputer/README.md`). When one arrives
addressed to this T-Beam's *current* tracker ID:

1. The OLED immediately shows a confirmation screen (new tracker ID, new
   SSID, "Connecting...") — `renderConfigReceived()` in
   `src/display/StatusDisplay.cpp` — before anything WiFi-related happens,
   so the screen doesn't sit frozen on the last normal status frame for the
   several seconds the next step can take.
2. `loop()` calls `applyConfigPush()` (`src/network/NetworkTask.h`), which
   writes the decoded push straight to `ConfigStore` (persisted to NVS
   immediately — see "Runtime config" in "Network task" above) and then
   blocks — up to `kConfigPushWifiTryMs + 2000`ms — for the network task's
   next connect attempt under the new settings: the new tracker ID and WiFi
   credentials win over `Config.h`'s `WIFI_SSID`/`WIFI_PASSWORD`/generated
   tracker ID from that point on, including after a reboot, then
   `tryConnectWifi(kConfigPushWifiTryMs)` attempts to connect with them,
   giving up after 15s rather than retrying forever. A config push is a
   deliberate, one-off admin action; if the
   pushed SSID/password turns out to be wrong (typo, wrong network selected
   on the Cardputer), retrying forever with no feedback would leave the
   device silently stuck. Blocking `loop()`'s task on the result here is a
   deliberate exception to "the LoRa task never blocks on WiFi" (see
   "Network task" above) — it's fine specifically because a config push is
   rare and explicit, not something that happens on every WiFi hiccup. The
   result — connected with an IP, or "Connect FAILED, check credentials" —
   is shown on-screen for a few seconds via `renderConfigApplyResult()`.

There's no ACK back to the Cardputer either way — a `pushConfig()` call
succeeding there only means its own radio transmitted, never that this
T-Beam received or applied it (see [gps-tracker-lora](../gps-tracker-lora)).
Check this T-Beam's screen (or serial log) to confirm.

**Why `listenTimeoutMs` matters more here than it looks.** `loop()` doesn't
pass an explicit timeout to `listenAndHandle()` — it uses the 2000ms
default, not the 800ms that was enough back when this only ever needed to
catch a ~312ms poll/response. A config push can run to ~1144ms of
time-on-air at max field lengths, and RadioLib's `receive(timeout)`
enforces its timeout as a hard wall-clock cutoff regardless of whether a
packet is already mid-reception (see
[gps-tracker-lora](../gps-tracker-lora)'s "SX1262 init" section for exactly
how) — reusing the smaller, poll-tuned timeout here would silently drop
any config push whose SSID+password combined length pushed it past ~800ms,
reproducing a bug we already spent real effort tracking down once for the
original poll/response protocol.

## Status screen

The onboard 1.3" SH1106 OLED is on the same kind of PMU-gated rail as the
LoRa radio — `ALDO1` this time ("6-axis, magnetometer, bme280, oled screen
power channel" per Meshtastic's `Power.cpp`), also off at reset, also
enabled by `setupPower()`. Its I2C connect() reports success regardless of
whether that rail is on, same as the LoRa radio's SPI `begin()` did — this
is the same class of bug twice, just a different peripheral.

I2C: `I2C_SDA`=17/`I2C_SCL`=18, address **`0x3D`** — not `0x3C`. Both ACK on
this bus, which looked like a floating-address-pin quirk, but they're two
different real chips: confirmed against actual Meshtastic firmware's own
boot log on this exact board (`"QMC6310N found at address 0x3C"` /
`"SH1106 found at address 0x3d"`). We had it backwards for a long time —
every display command was silently landing on the magnetometer instead,
which is why `connect()`/`init()` kept reporting success while the screen
stayed blank. Shows, refreshed twice a second:

```
Boot #12  Up:45s
ID: UFIG  Bat:87%
WiFi:OK  MQTT:OK
Team: czerwony
LoRa: ready  poll 3s ago
GPS: 52.2297,21.0122
```

Six rows at a 10px pitch (was five at 12px, before the GPS line; WiFi and
MQTT used to each get their own row and showed the WiFi IP, until adding a
team row meant something had to give — see `team`'s doc in
`configManagement/RuntimeConfig.h`) to fit in the SH1106's 64px height —
not visually confirmed on real hardware yet, so if the rows look cramped
or overlap, that's the first thing to revisit in `renderStatusDisplay()`.

Battery percent comes from the AXP2101's fuel gauge (`getBatteryPercent()`
in `src/power/PowerInit.cpp`) — shows `Bat:--` if no battery is connected (USB-only)
or the PMU wasn't found at boot. The `GPS:` line shows `searching (Nsat)`
until `hasGpsFix()` is true (see "GPS" above), then switches to the fix
itself.

`Boot #` is persisted in NVS and increments every boot — since live uptime
resets to 0 on every reset, this is the thing to watch to confirm a reboot
actually happened if you looked away from the screen at the wrong moment.

## Layout

Each concern gets its own directory under `src/` -- `main.cpp` is the only
file left at the top level, and it's wiring, not logic:

```
platformio.ini — build config, targets esp32-s3-devkitc-1 (same MCU/arch as T-Beam Supreme)

src/main.cpp   — setup()/loop() orchestration: LoRa listening, GPS, and the
                 status display run here on core 1; WiFi/MQTT/reporting run
                 on NetworkTask's own task (core 0)

src/gps/       — GpsReader.h,.cpp: onboard u-blox GNSS module, NMEA over
                 Serial1 parsed by TinyGPSPlus; also the mutex-protected fix
                 snapshot the network task reads (see "Network task" above)

src/lora/      — vendored from gps-tracker-lora (own copy, not shared with
                 cardputer): LoraRadio.h,.cpp (SX1262/RadioLib wrapper, incl.
                 config-driven setOutputPower()), LoraScanner.h,.cpp
                 (active-poll discovery + config-push wire format),
                 LoraCrypto.h,.cpp (AES-256 for both), LoraPins.h (T-Beam
                 Supreme's onboard SX1262 pins)

src/power/     — PowerInit.h,.cpp: AXP2101 PMU, enables the full
                 LILYGO_TBEAM_S3_CORE rail set from Meshtastic's Power.cpp
                 (axpChipInit()) -- LoRa (ALDO3), OLED/sensors (ALDO1/ALDO2),
                 GNSS (ALDO4), m.2 (DCDC3), SD (BLDO1); also owns
                 PWR-button (PMU power-key) IRQ detection

src/sleep/     — SleepControl.h,.cpp: light sleep, entered/exited via the
                 PWR button

src/network/   — vendored from gps-tracker-common (own copy): TrackerReporter
                 .h,.cpp (WiFi/MQTT/location-publish, ConfigStore-driven, no
                 persistence of its own) and NetworkTask.h,.cpp (the FreeRTOS
                 task that owns it, core 0 -- see "Network task" above)

src/display/   — StatusDisplay.h,.cpp: onboard SH1106 OLED status screen,
                 incl. the received-config full-screen messages

src/configManagement/ — Config.h (compile-time defaults/secrets, edit before
                 flashing), RuntimeConfig.h (the runtime-configurable
                 fields), ConfigStore.h,.cpp (the single source of truth,
                 NVS-persisted, safe for concurrent reads + exclusive
                 writes from any task -- see "Network task" above), RwLock.h
                 ,.cpp (the reader-writer lock ConfigStore is built on)
```

## Next steps

- Swap the generic `esp32-s3-devkitc-1` board for T-Beam Supreme's actual
  pin/variant definitions — see
  `../firmware/boards/tbeam-s3-core.json` and `../firmware/variants/esp32s3/`
  in the Meshtastic firmware tree for reference.
- Confirm the tightened 6-row status screen layout (see "Status screen")
  actually looks right on real hardware, not just that it compiles.
