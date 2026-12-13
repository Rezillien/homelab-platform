#pragma once

#include <Arduino.h>
#include <vector>

#include "LoraRadio.h"

struct LoraDiscoveredDevice {
    String id;
    float rssi;
};

// Full per-device config payload for pushConfig() -- every field
// RuntimeConfig on the T-Beam side can hold (see t-beam/src/configManagement/
// RuntimeConfig.h) except the compile-time-only LoRa frequency/duty-cycle/
// shared-key values, which are never pushed (see t-beam's Config.h for why).
// Mirrors what the Cardputer's ConfigStore persists (see
// cardputer/src/ConfigStore.h's TrackerFullConfig), but this library doesn't
// depend on ConfigStore itself, just these fields.
struct TrackerConfigPush {
    String ssid;
    String password;
    String trackerId; // trackerId the destination device should adopt
    String mqttHost;
    uint16_t mqttPort = 0;
    String mqttUsername;
    String mqttPassword;
    uint32_t reportIntervalMs = 0;
    int8_t loraTxPowerDbm = 0;
    // Which gps-tracker-server preset team ("czerwony"/"zielony"/
    // "niebieski"/"zolty") this tracker should report itself as belonging
    // to -- empty means no team hint. Mirrors RuntimeConfig::team on the
    // T-Beam side; TrackerReporter::reportLocation() sends it with every
    // position report, and the backend auto-assigns the tracker to that
    // team on first sight if it isn't already on one (see
    // gps-tracker-server/internal/game/game.go's presetTeams and
    // handlers.go's handleIngest). No shared code between the Go backend
    // and this firmware, so the four preset IDs are duplicated here
    // deliberately (see main.cpp's kTeamIds on the Cardputer side).
    String team;
};

// What listenAndHandle() heard and did, so the caller can react to a
// received config push (this class only decodes the wire format -- it knows
// nothing about WiFi/NVS/persistence, applying it is the caller's job).
enum class LoraListenEvent {
    kNone,           // timeout, undecryptable, or a packet not addressed to/relevant for us
    kAnsweredPoll,   // heard a poll, replied with myId
    kConfigReceived, // heard a config push addressed to myId -- result.config is now valid
};

// Everything listenAndHandle() might report in one call, since it can only
// signal one event per call and different events carry different payloads.
struct LoraListenResult {
    LoraListenEvent event = LoraListenEvent::kNone;
    TrackerConfigPush config; // valid iff event == kConfigReceived
};

// Active-poll LoRa device discovery: one side broadcasts a POLL, any device
// listening replies with its own ID after a random backoff, wide relative
// to a reply's time-on-air (reduces collisions when several devices are in
// range -- see the backoff comment in LoraScanner.cpp for the math). Both
// roles live here so either firmware can call either one -- for now only
// the Cardputer calls scan() and T-Beams only call listenAndHandle(), but
// nothing here assumes that; a T-Beam could poll too if that's ever useful.
class LoraScanner {
  public:
    // key must point to 32 bytes (LoraCrypto::kKeyLen), the same value on
    // every device that should be able to talk to each other.
    LoraScanner(LoraRadio &radio, const uint8_t *key);

    // Configures response retransmission for listenAndHandle()'s poll reply: besides the
    // initial reply, send `retries` additional copies of the same response,
    // each after its own random 0..retryIntervalMs delay (and its own CAD
    // check -- see the class comment). Our reply protocol has no return
    // trip: the scanner never tells a responder whether its reply was
    // actually received, so there's nothing to conditionally retry against
    // (contrast Meshtastic's ACK/NAK-driven ReliableRouter). This is blind
    // redundancy instead -- extra copies simply raise the odds that at least
    // one lands in a scan window without colliding with another tracker's
    // reply. The scanner already dedups by id, so duplicate copies that do
    // arrive are harmless. Defaults to retries=0 (send once, original
    // behavior) -- call this to opt in. Each board can tune this via
    // LORA_RESPONSE_RETRIES / LORA_RESPONSE_RETRY_INTERVAL_MS in its
    // config.h; more retries raises delivery odds but also raises total
    // airtime used per poll answered, so scan()'s windowMs may need to grow
    // to match if you push these up a lot.
    void setResponseRetries(uint8_t retries, uint32_t retryIntervalMs = 1000);

    // Initiator role. Broadcasts a poll and collects replies for windowMs.
    // Generous default: a responder only checks for the poll once per
    // loop() iteration (typically every several hundred ms, see
    // listenAndHandle()'s own doc), plus a random 0-3000ms reply backoff
    // (wide on purpose -- see the backoff comment in LoraScanner.cpp for why
    // it needs to be much bigger than a reply's ~312ms time-on-air to avoid
    // near-certain collisions between two or more replying devices), plus
    // its own ~300ms+ reply time-on-air.
    std::vector<LoraDiscoveredDevice> scan(uint32_t windowMs = 6000);

    // Responder role. Listens for up to listenTimeoutMs for one packet and
    // dispatches based on what it turns out to be: a POLL (reply with myId
    // after a random backoff, same as this method always did), or a config
    // push addressed to myId (decode it into result.config and report
    // kConfigReceived, without applying it). Anything else -- a timeout, an
    // undecryptable packet, a config push addressed to a different device
    // -- reports kNone. One receive() call handles all of this rather than
    // polling separately per message type, because the radio can only be
    // listening for one packet at a time anyway -- there's nothing to gain
    // from (and real cost to, in doubled dead-listening time) splitting
    // this into multiple receive() calls per loop() iteration.
    //
    // Meant to be called repeatedly from a loop() -- each call blocks for at
    // least listenTimeoutMs (plus a reply's backoff and any retries, only
    // when it answers a poll). listenTimeoutMs must exceed the actual
    // time-on-air of the *longest* packet you might receive, with real
    // margin -- RadioLib's receive(timeout) enforces this as a hard
    // wall-clock cutoff via its own software poll loop (it calls standby(),
    // forcibly aborting reception, once its own elapsed time exceeds
    // timeout -- this happens regardless of whether the SX1262 itself has
    // already locked onto a valid sync word and is mid-packet; a shorter
    // timeout does NOT extend just because reception is in progress). This
    // single call handles every message type, so listenTimeoutMs has to
    // cover the worst case among all of them, not just the smallest: a
    // poll/response is small (well under 500ms at SF9/125kHz), but a config
    // push carries the full per-device config now (see TrackerConfigPush)
    // and runs to kConfigPushMaxPlainLen bytes at max field lengths (see
    // LoraScanner.cpp -- LoraRadio::getTimeOnAirMs() is the source of truth
    // for what that costs in ms, not a hand-rolled formula here). 3000ms is
    // the default for real margin over that worst case, not 800ms (which
    // was fine when this only ever needed to catch polls) or the old
    // 2000ms (sized for a smaller pre-full-config payload). A too-short
    // timeout here reproduces exactly the "receive() timeout shorter than
    // packet time-on-air" bug that took real debugging effort to track down
    // for the original poll/response protocol -- see
    // gps-tracker-lora/README.md's "SX1262 init" section.
    LoraListenResult listenAndHandle(const String &myId, uint32_t listenTimeoutMs = 3000);

    // Initiator role. Encrypts and sends a config-push packet addressed to
    // destinationId -- the ID a target device is currently broadcasting
    // (e.g. from a scan() result), so only the intended device applies it
    // even though the send itself is a broadcast on the shared channel like
    // everything else in this protocol. One-shot: no ACK, no automatic
    // retry (unlike listenAndHandle()'s poll replies, there's no
    // setResponseRetries()-style redundancy here yet) -- the caller decides
    // whether to try again, e.g. by calling this again. Returns false if
    // any field is too long to fit in a single packet (destinationId/
    // trackerId over 16 bytes, ssid over 32, password over 64, mqttHost
    // over 24, mqttUsername over 12, mqttPassword over 28, team over 12 --
    // see the kMax*Len constants in LoraScanner.cpp) or if encryption/the CAD-gated
    // send fails. A `false`
    // return only means the local send failed -- as always in this
    // protocol, there's no way to know from here whether the destination
    // device actually received and applied it (see listenAndHandle() /
    // TrackerReporter::setWifiCredentials() on the T-Beam side for what
    // "applied" means).
    bool pushConfig(const String &destinationId, const TrackerConfigPush &config);

  private:
    // Backoff + CAD-gated send (+ retries) of a response to a heard poll --
    // factored out of listenAndHandle() so that method's job is purely
    // "receive one packet and dispatch by type."
    void respondToPoll(const String &myId, uint32_t requestId);

    LoraRadio &radio_;
    const uint8_t *key_;
    uint8_t responseRetries_ = 0;
    uint32_t responseRetryIntervalMs_ = 1000;
};
