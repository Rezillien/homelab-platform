# gps-tracker-lora

Shared PlatformIO library for the two firmware boards in this project
([t-beam](../t-beam) and [cardputer](../cardputer)): encrypted active-poll
LoRa device discovery and a config-push message to send a WiFi/tracker-ID
config to one specific discovered device, over an SX1262, via
[RadioLib](https://github.com/jgromes/RadioLib).

Not a standalone project — it's consumed via a local `symlink://` dependency
in the boards' `platformio.ini`, e.g.:

```ini
lib_deps =
    jgromes/RadioLib@^7.2.1
    symlink://../gps-tracker-lora
```

## How discovery works

There's no LoRa equivalent of a WiFi beacon frame to passively scan for, so
this is an active request/response protocol:

1. The initiator (`scan()`) broadcasts an encrypted POLL packet and listens
   for replies for a given window.
2. Every device running `listenAndHandle()` that hears a valid POLL waits a
   random backoff (0-3000ms) and replies with its own device ID.
3. The initiator collects replies (deduped by ID) along with each one's RSSI.

The backoff has to be wide relative to a reply's actual time-on-air
(~312ms at SF9/125kHz) or it barely reduces collisions at all — LoRa has no
collision detection, so two replies whose airtime overlaps just garble each
other and both are lost. For a uniform backoff over `[0,T)`, the probability
two devices' replies overlap works out to `1-((T-D)/T)²` where `D` is the
time-on-air. The backoff started out far too narrow (`T=400ms`, `D≈312ms`),
which put that probability at **~95% for just two devices** — collisions
were the default outcome, not the exception, which is why a scan with
several trackers in range would almost always come back with at most one.
Widening it to `T=3000ms` (with `scan()`'s window widened to `6000ms` to
match) brings that down to ~20% for two devices.

Both roles live in the same `LoraScanner` class — nothing here assumes only
one side ever polls. Right now `cardputer` is the only one that calls
`scan()` and `t-beam` only calls `listenAndHandle()`, but a T-Beam could
call `scan()` too if that's ever useful (e.g. trackers discovering each
other directly).

Two more layers on top of the backoff, both borrowed from how Meshtastic
handles the same problem (see its `RadioLibInterface`/`ReliableRouter`) but
adapted to a protocol that, unlike Meshtastic's, has no return-trip ACK:

- **Listen-before-talk (CAD).** Immediately before every send — the poll,
  each reply, each retry — `sendWithCad()` (in `LoraScanner.cpp`) checks
  `LoraRadio::isChannelActive()`, which puts the SX1262 into Channel
  Activity Detection mode for a few LoRa symbols and reports whether a
  preamble is currently on the channel. If busy, it waits a short random
  moment and rechecks (up to 5 tries) before giving up and sending anyway.
  This is the same technique as Meshtastic's `isChannelActive()` ahead of
  every transmission — it catches the case where a transmission is already
  in progress at the moment we're about to key up, which a purely
  time-based random backoff can't (two devices can independently pick
  backoff values that are individually fine but still land close enough to
  overlap).
- **Configurable response retransmission.** `LoraScanner::setResponseRetries(retries,
  retryIntervalMs)` makes a responder send `retries` extra copies of the
  same reply, each after its own random `0..retryIntervalMs` delay (and its
  own CAD check). Meshtastic's `ReliableRouter` retransmits *conditionally*
  — only if no ACK/implicit-ACK arrives within a timeout — because it has a
  return trip to base that decision on. Our reply protocol doesn't: the
  scanner never tells a responder whether its reply was received, so
  there's nothing to condition a retry on. This is blind redundancy instead
  — more independent chances for a copy to land in a scan window without
  colliding with another tracker's reply. The scanner already dedups by id,
  so extra copies that do arrive cost nothing beyond airtime. Off by
  default (`retries=0`, i.e. today's single-send behavior); each board's
  `config.h` sets `LORA_RESPONSE_RETRIES` /
  `LORA_RESPONSE_RETRY_INTERVAL_MS` and passes them to
  `setResponseRetries()` in `setup()`. More retries raises delivery odds
  but also raises total airtime spent per poll answered — if you push this
  up a lot, `scan()`'s `windowMs` needs to grow to match, since it still
  has to overlap the last retry's possible send time.

## Pushing a config to one device

`pushConfig(destinationId, config)` is a third message type
(`kMsgConfigPush`) on top of the same `LoraScanner` class: it encrypts and
sends a `TrackerConfigPush{ssid, password, trackerId}` addressed to
`destinationId`. There's no separate addressing at the radio/link layer —
every message in this protocol goes out as a broadcast on the shared
channel — so `destinationId` (the target device's currently-broadcasting ID,
e.g. from a `scan()` result) travels *inside* the encrypted packet, and it's
up to the receiving side (`listenAndHandle()`) to check it against its own
current ID before reporting it to the caller. Fields are packed as a 1-byte
length prefix followed by that many raw bytes (`packString()`/`unpackString()`
in `LoraScanner.cpp`), the simplest thing that holds four variable-length
fields without pulling in a JSON/protobuf dependency; max sizes are 16 bytes
for `destinationId`/`trackerId`, 32 for `ssid` (802.11's own max), 64 for
`password` (WPA2-PSK's max is 63). At the cap that's 165 bytes on the air
including GCM overhead — notably longer than a ~33-byte poll/response, so
expect a proportionally longer time-on-air (see "SX1262 init" below for the
actual numbers, and why they matter), but still well under the SX1262's
255-byte payload limit.

Sending goes through `sendWithCad()` (the same listen-before-talk check as a
poll reply), but unlike replies it has no `setResponseRetries()`-style
redundancy yet — it's a single send, no automatic retry, and no ACK at all:
`pushConfig()` returning `true` only means the local radio's transmit
succeeded, not that the destination device actually received or applied it.

**Receiving side.** `listenAndHandle()` is one shared receive-and-dispatch
call for every message type this library defines (see the function's own
doc in `LoraScanner.h` for why one call handles all of them rather than
polling separately per type): it decrypts whatever arrived, and if it's a
`kMsgConfigPush` addressed to `myId`, unpacks it into the returned
`LoraListenResult`'s `config` field and reports
`LoraListenEvent::kConfigReceived` instead of applying anything itself --
this library only knows the wire format, not WiFi/NVS/persistence. Applying
a received config is the caller's job: on `t-beam`, that's calling
[gps-tracker-common](../gps-tracker-common)'s
`TrackerReporter::setTrackerId()` / `setWifiCredentials()`, then
`tryConnectWifi()` for a bounded (not indefinite) attempt with the new
credentials so a bad push (typo, wrong network) can't hang the device with
no feedback — see `t-beam/src/main.cpp`'s handling of `kConfigReceived` and
`t-beam/README.md`'s own section on this.

## Encryption

Every packet is AES-256-GCM encrypted with a single key baked into every
device (`LORA_SHARED_KEY` in each board's `config.h` — same 32 bytes on
both). This is a "keep casual listeners from reading traffic" measure, not a
hardened security boundary: since every device carries the same key, anyone
with firmware access (or a dumped chip) has it too. GCM does mean a
corrupted or tampered packet is rejected outright (`decrypt()` returns 0)
rather than silently misinterpreted, which is worth having even at this
trust level. A fresh random nonce is generated per packet — required for
GCM's guarantees, since reusing a nonce with the same key breaks its
security properties.

## SX1262 init

`LoraRadio::begin()` calls RadioLib's `SX1262::begin()`, but that alone
wasn't enough to get real transmit/receive working — every call reported
success while nothing actually went over the air, on two different boards.
The fix came from diffing our sequence against actual Meshtastic firmware's
boot log on the same hardware (`SX126xInterface.cpp`), not just its source:
four extra steps RadioLib's `begin()` doesn't do on its own, all applied
after `begin()` succeeds:

- `setCurrentLimit(140.0)` — the SX1262's PA over-current-protection limit.
  RadioLib/the chip's power-on default can clamp lower, silently reducing
  actual transmit power with no error from anything.
- `setRfSwitchPins(RADIOLIB_NC, RADIOLIB_NC)` — a no-op given neither board
  defines discrete RXEN/TXEN pins (DIO2 drives the antenna switch instead),
  but Meshtastic calls it unconditionally regardless, so we do too.
- `setRxBoostedGainMode(true)` — better RX sensitivity.
- Writing bit 0 of register `0x8B5` directly — an undocumented
  Heltec/Semtech-recommended patch for RX sensitivity, not something
  RadioLib applies on its own.

Even after those four, our own protocol was still going nowhere while real
Meshtastic firmware on the same two boards could reach each other fine.
Two more gaps, found in this order:

- `begin()`'s `power` argument was left at RadioLib's default of 10 dBm
  (~10mW); Meshtastic's boot log showed it transmitting at **22 dBm**
  (~158mW, `"Final Tx power: 22 dBm"`) on this exact hardware. That ~12dB
  is the difference between a marginal link and a reliable one depending
  on real distance/obstruction between the two boards.
- **The actual bug.** `LoraRadio::receive()`'s timeout was 100-200ms, but
  our encrypted packets take ~312ms to transmit at SF9/125kHz (a 33-byte
  POLL: 50ms preamble + 262ms payload, by the standard LoRa airtime
  formula). Tracing into RadioLib's own `SX126x::receive()` shows why a
  short timeout doesn't just delay reception, it loses the packet outright:
  the function's wait loop is `while (!IRQ pin) { if (millis() - start >
  timeoutInternal) break; }`, then unconditionally calls `standby()` on
  that break — forcing the radio out of receive mode — before ever checking
  whether a valid sync word had already been locked. Even if the SX1262's
  own hardware would have kept receiving a packet already in progress,
  RadioLib's wrapper aborts it anyway once its own wall-clock deadline
  passes. A timeout shorter than the packet's time-on-air can therefore
  structurally never catch a full packet, no matter how the polling loop's
  timing lines up. RadioLib's own source is explicit that its authors
  expect real margin here too: passing `timeout=0` makes it auto-calculate
  "500% of expected time-on-air" internally. `LoraScanner::scan()`'s
  per-call receive and `listenAndHandle()`'s poll/response path both
  use 800ms, comfortably above the ~312ms figure — but `listenAndHandle()`
  handles every message type through one shared receive() call (see
  "Pushing a config to one device" above), and a full-size config push
  runs to **~1144ms** (worked out with the same airtime formula, at the
  165-byte on-air cap), so its default `listenTimeoutMs` is 2000ms, not
  800ms — reusing the smaller poll-tuned value here would silently
  reproduce this exact bug for any config push whose combined SSID+password
  length pushed it past ~800ms of time-on-air.

If you're porting this to a different SX126x-family board, re-checking
against that board's actual working Meshtastic boot log (not just reading
`SX126xInterface.cpp`) is the fastest way to catch anything else missing —
that's how both the four extra init steps above and the TX power gap were
actually found, not from source reading alone.

## Regulatory compliance (EU)

The 22 dBm figure above was copied from Meshtastic's boot log without also
copying the frequency it came from — for a while this project ran at
`868.0`MHz (the bottom of ETSI EN 300 220's 868.0-868.6MHz sub-band, whose
limit is 25mW/**14 dBm** ERP) while transmitting at **22 dBm (~158mW)**,
about 6x over that sub-band's legal ceiling. The two settings weren't
actually consistent with each other; nothing in the code enforced that they
had to be.

ETSI doesn't treat "868MHz" as one uniform allocation — the 863-870MHz
range is split into several sub-bands, each with its own power/duty-cycle
trade-off. The two relevant ones here:

| Sub-band | ERP limit | Duty cycle |
|---|---|---|
| 868.0-868.6MHz | 25mW (14 dBm) | ≤1% (or LBT+AFA instead of the cap) |
| 869.4-869.65MHz (Meshtastic's `EU_868`) | 500mW (27 dBm) | ≤10% |

22 dBm is legal in the second one, not the first. `LORA_FREQUENCY_MHZ` in
t-beam/cardputer's `config.h` is now `869.525`MHz — the center of the
middle of the 3 official ETSI channels in that sub-band (869.410,
**869.4625**, 869.577MHz per Meshtastic's own `RadioInterface.cpp` comment;
869.525 is also the long-established default "EU868 RX2" frequency used
across the wider LoRaWAN ecosystem, so it's a well-trodden choice, not an
arbitrary one). This only fixes the frequency side, though — the higher
27 dBm ceiling in this sub-band comes with a **10% duty-cycle requirement**
that has to actually be tracked and enforced, not just assumed.

**Duty-cycle enforcement** lives in `LoraRadio`, not `LoraScanner`, since
it's fundamentally a property of the physical transmitter (like CAD),
applying uniformly to every message type with no per-type opt-out:

- `LoraRadio::getTimeOnAirMs(len)` asks RadioLib/the SX1262 itself for the
  on-air time of a `len`-byte packet at the radio's *current* modulation
  settings, rather than hand-recomputing the standard LoRa airtime formula
  a third time in this codebase (see "SX1262 init" above for the first two
  places it's already used) — this can't silently drift out of sync with
  reality if SF/BW/CR ever change, the way a copy-pasted formula could.
- `LoraRadio::setDutyCycleLimit(percent, windowMs = 3600000)` configures a
  rolling-window budget (ETSI's "duty cycle... over any one hour period" —
  hence the 1-hour default). Firmware calls this once, right after
  `begin()`, with the region's actual limit
  (`LORA_DUTY_CYCLE_PERCENT` in `config.h`, `10` for the 869.4-869.65MHz
  band above).
- Every `send()` checks `canTransmit(len)` first and refuses (returns
  `false`, logs why) rather than transmit a packet that would push usage
  over budget. Because this check lives inside `send()` itself — the one
  chokepoint every message type already goes through — there is no way for
  a poll, reply, retry, or config push to bypass it; enforcement doesn't
  depend on every call site remembering to check.
- Usage is tracked in a fixed-capacity (1024-entry) log of recent
  transmissions' `(timestamp, airtimeMs)`, scanned (summing only entries
  still inside the rolling window) rather than physically pruned — simpler
  than a true FIFO, and sized well above this library's current realistic
  cadence (poll replies and occasional config pushes). See the capacity
  constant's doc in `LoraRadio.h` for the honest failure mode if that
  assumption is ever wrong (it undercounts, not overcounts — the unsafe
  direction — rather than silently being risk-free), including for any
  future higher-cadence message type (e.g. periodic GPS-location
  broadcasts) added to this library.

**What this does and doesn't cover.** This addresses the *RF operating
parameters* — frequency, power, duty cycle — that make transmitting on
this band legal under ETSI EN 300 220. It does not address whether a
finished device is conformity-assessed under the EU Radio Equipment
Directive (2014/53/EU) — CE marking, a Declaration of Conformity, and
harmonized-standard documentation for RF/EMC/exposure are a separate,
product-level obligation that generally only attaches once equipment is
*placed on the market* (made available to others in a commercial context).
Equipment built and kept for personal/private use is generally outside
that specific obligation, but the RF parameters above apply to the act of
transmitting regardless of who owns the hardware or whether it was ever
sold. None of this is legal advice — if this project is ever used beyond a
small trusted group, verify against your national spectrum regulator or
someone with EU product-compliance expertise rather than relying solely on
this README.

## API

```cpp
#include <LoraRadio.h>
#include <LoraScanner.h>

LoraPins pins = { .cs = ..., .irq = ..., .rst = ..., .busy = ...,
                   .sck = ..., .miso = ..., .mosi = ... };
LoraRadio radio(pins);
radio.begin(915.0); // MHz -- must match on both ends, and your region (869.525 in the EU, see "Regulatory compliance" above)
radio.setDutyCycleLimit(10); // required alongside the frequency above, not optional -- see "Regulatory compliance"

LoraScanner scanner(radio, LORA_SHARED_KEY); // key: 32 bytes, LoraCrypto::kKeyLen

// Initiator (e.g. Cardputer's "Scan for trackers" menu item):
for (auto &device : scanner.scan(6000)) {
    // device.id, device.rssi
}

// Responder (e.g. T-Beam's loop(), called periodically):
LoraListenResult result = scanner.listenAndHandle(myTrackerId);
switch (result.event) {
    case LoraListenEvent::kAnsweredPoll:   /* replied to a poll */              break;
    case LoraListenEvent::kConfigReceived: /* apply result.config.{ssid,...} */ break;
    case LoraListenEvent::kNone:                                                break;
}

// Push a config to one discovered device (e.g. Cardputer's
// "Scan for trackers" -> select a device -> pick a saved config):
TrackerConfigPush push{ssid, password, trackerId};
scanner.pushConfig(destinationId, push); // destinationId: from a scan() result
```
