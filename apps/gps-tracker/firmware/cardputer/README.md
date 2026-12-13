# cardputer

Firmware for the M5Stack Cardputer Adv with CAP LoRa 1262 (ESP32-S3). Its job
is to be the admin device: build a WiFi + tracker-ID config for a
[t-beam](../t-beam) tracker on-device (screen + physical keyboard), ready to
be pushed over LoRa once that link exists. It can also optionally emulate a
tracker itself, off by default.

## On-device menu

Built on **M5Unified + M5GFX**, M5Stack's own SDK for this board — same
stack their official Cardputer Adv reference demo
(M5Cardputer-UserDemo) uses. An earlier version of
this app hand-rolled the ST7789 display driver and I2C pin config instead
(porting pieces of Meshtastic's firmware); that took several rounds of
on-hardware debugging (wrong PSRAM flag, wrong panel orientation, a keyboard
poll gated on an interrupt line nothing ever enabled) to even boot cleanly.
M5Unified's `M5.begin()` auto-detects this exact board — panel pins,
orientation, backlight, and the I2C bus's SDA/SCL pins — so none of that is
hand-configured here anymore. The keyboard driver switched the same way, to
`Adafruit_TCA8418` on `M5.begin()`'s auto-configured `Wire`, matching
`M5Cardputer-UserDemo`'s own driver.

Boots straight into a menu. The title bar shows battery percentage, e.g.
`gps-tracker admin (82%)`, from M5Unified's `M5.Power.getBatteryLevel()`
(omitted if the device reports it unavailable, e.g. no battery / USB-only
power with some builds):

- **New tracker config** — scans WiFi, lets you pick an SSID, enter its
  password, and confirm/edit a tracker ID (defaults to a 4-letter label
  derived from the *Cardputer's own* MAC, purely as a starting suggestion —
  edit it to match the actual T-Beam this config is for). Saves
  `/configs/{trackerId}.json` on the Cardputer's LittleFS, e.g.:
  ```json
  {"ssid":"MikroTik-1071EC","password":"...","trackerId":"QXVT"}
  ```
  Nothing consumes these files yet — that's the LoRa config-push, still to
  build (device discovery below is the first piece of that).
- **Manage configs** — lists every saved config as `{trackerId} ({ssid})`;
  selecting one opens an **Edit / Copy / Delete** action menu:
  - **Edit** lists the config's three fields (SSID, password, tracker ID)
    with their current values; picking one opens a text field pre-filled
    with the current value to overwrite it. Editing "Tracker ID" renames
    the underlying `/configs/{trackerId}.json` (deletes the old file, since
    the tracker ID *is* the filename) and returns to the config list, since
    the id you started editing no longer names anything afterward. Loops
    back to the field list after SSID/password edits so more than one
    field can be changed in one visit.
  - **Copy** asks for a new tracker ID (defaulting to a fresh MAC-derived
    suggestion, same as "New tracker config") and duplicates the SSID/
    password under it — the two ways this is useful: reusing a WiFi
    network's credentials for another T-Beam, or making a backup before
    trying an edit. Refuses (with a banner) if you leave the ID unchanged.
  - **Delete** is unchanged: confirms before deleting
    `/configs/{trackerId}.json`.

  Like every save in this app, an ID that collides with an existing config
  (via Edit's rename or Copy) silently overwrites it — same as "New tracker
  config". ESC at any step backs out one level; the config list refreshes
  and reopens after any action so several configs can be managed in one
  visit. Shown as "No configs saved" if `/configs` is empty.
- **Scan for trackers** — broadcasts an encrypted LoRa poll and lists every
  T-Beam that answers within a 6s window (needs margin for a responder's
  poll-check cadence + a wide random reply backoff + a channel-activity
  check + any configured retransmissions + reply time-on-air, not just the
  raw radio timing — see [gps-tracker-lora](../gps-tracker-lora) for the
  full collision-avoidance story: with multiple trackers replying to the
  same poll, a too-narrow backoff makes their replies collide on-air), with
  RSSI. Selecting a result opens a submenu of every saved config
  (`{trackerId} ({ssid})`); picking one encrypts and sends it addressed to
  that device's currently-broadcasting ID via
  [gps-tracker-lora](../gps-tracker-lora)'s `LoraScanner::pushConfig()`, so
  only the T-Beam whose *current* tracker ID matches is meant to act on it
  even though the send itself goes out as a broadcast like everything else
  in this protocol. On the receiving end, `t-beam` (see its README) applies
  it and attempts a bounded-timeout WiFi connect with the new credentials,
  showing the result on its own OLED — but the banner shown here only
  reports whether *this device's send* succeeded, not whether the T-Beam
  actually received or applied it (there's no ACK in this protocol; check
  the T-Beam's screen or its serial log to confirm). ESC on the results
  list returns to the main menu; ESC on the config submenu returns to the
  (still-open) results list so you can try another device or config without
  rescanning.
- **GPS reporting: OFF/ON** — toggle (persisted, default OFF). When turned
  on, this Cardputer starts acting like `../t-beam`: connects to
  `config.h`'s hardcoded WiFi/MQTT and periodically reports a fixed
  lat/lon, using the same [TrackerReporter](../gps-tracker-common). Press
  ESC to stop. Note the initial connect blocks — if `config.h`'s
  `WIFI_SSID` isn't reachable, the screen won't return until it is, which
  is exactly why this defaults to off.

Keyboard: ENTER selects. On menu screens (not text fields), `~`/`` ` ``
cancels/backs out and `,`/`;`/`.`/`/` are left/up/down/right — no Fn needed.
Inside a text field (password, tracker ID) those same keys type their
literal character instead, since passwords can legitimately contain them;
Fn+`` ` `` still works as ESC there. This is `KeyMode` in
`src/keyboard/Keyboard.h` — `Menu` sets `Navigation`, `TextInput` sets `Text`
for the duration of `run()` and restores `Navigation` on the way out.

## Setup

1. Edit `include/config.h` — only used by the optional GPS-reporting mode,
   not by the config-builder menu itself:
   - `WIFI_SSID` / `WIFI_PASSWORD`
   - `MQTT_HOST` / `MQTT_PORT` / `MQTT_USERNAME` / `MQTT_PASSWORD` — the
     mosquitto broker. Set the host and credentials of your own broker.

   `LORA_FREQUENCY_MHZ` / `LORA_SHARED_KEY` / `LORA_DUTY_CYCLE_PERCENT` in
   the same file *are* used by "Scan for trackers" (unlike the WiFi/MQTT
   settings above) — must be identical on every T-Beam this Cardputer
   should discover. `LORA_FREQUENCY_MHZ` and `LORA_DUTY_CYCLE_PERCENT` are
   also a matched regulatory pair, not independent settings — see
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
   Boot prints a `boot: ...` checkpoint before/after each init stage
   (LittleFS, display, keyboard), plus what `M5.getBoard()` detected — should
   read `board=24 (24=CardputerADV, 14=Cardputer)`. If it reads `14`, the
   ADV-specific I2C probe M5GFX does at boot didn't see what it expected and
   fell back to the plain-Cardputer profile — worth investigating before
   anything else, since the panel offsets differ between the two.

**If the keyboard ever goes completely unresponsive** (boots fine, TCA8418
found on I2C, but no key ever registers) after a run of repeated
flash/reset cycles: fully unplug the USB cable and plug it back in, rather
than just re-flashing. `esptool`'s "hard reset via RTS pin" only resets the
ESP32-S3 itself — the TCA8418 keyboard controller is a separate IC that
stays powered through that reset, and its internal scan state machine can
apparently get stuck after enough resets land at the wrong moment. A real
power cycle clears it; nothing in firmware needs to change.

## Layout

```
platformio.ini          — targets m5stack-stamps3, pulls in m5stack/M5Unified
                           and adafruit/Adafruit TCA8418
include/config.h         — WiFi/MQTT settings for the optional GPS-reporting mode
src/keyboard/Keyboard.h,.cpp — Adafruit_TCA8418 + a {plain,shift,fn} key map for
                           this board's physical layout, matching
                           ../M5Cardputer-UserDemo/main/hal/keyboard/keyboard.cpp's
                           raw-event decode and remap, trimmed to what this
                           app needs (no BLE/IR/emote Fn-actions)
src/LoraPins.h           — CAP LoRa 1262 module's SX1262 pins
src/LoraAntenna.h,.cpp   — CAP LoRa's antenna-switch (PI4IOE5V6408) init, ported
                           from Meshtastic's variant.cpp -- without this RadioLib
                           reports success but nothing goes over the air
src/ui/Display.h,.cpp    — M5.begin() bring-up; exposes M5.Display as `display`
src/ui/Menu.h,.cpp       — scrollable option-list picker (fresh code)
src/ui/TextInput.h,.cpp  — single-line text field with cursor, backspace,
                           optional password masking (fresh code)
src/ConfigStore.h,.cpp   — writes /configs/{trackerId}.json to LittleFS; also
                           holds the GPS-reporting on/off flag (NVS)
src/main.cpp             — the menu app itself
```

`Menu`/`TextInput` are written from scratch — no reference implementation to
lift a generic "picker" widget from (Meshtastic's own menu code is thousands
of lines fused to `NodeDB`/`MeshRadio`/message state; M5Cardputer-UserDemo's
UI is built on a whole separate app-framework, `mooncake`, for its own
different set of demo apps).

## Next steps

- Extend `gps-tracker-lora`'s protocol beyond discovery: actually push a
  saved `/configs/{trackerId}.json` out to the matching T-Beam Supreme over
  LoRa, replacing its hardcoded `config.h`. "Scan for trackers" is the
  discovery half of this; picking a scan result should kick off the push.
- A screen to browse/delete saved configs on LittleFS.
- Real GPS reads for the optional reporting mode, instead of `config.h`'s
  fixed `FIXED_LAT`/`FIXED_LON`.
