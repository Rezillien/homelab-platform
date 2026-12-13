#pragma once

#include <Arduino.h>
#include <RadioLib.h>

struct LoraPins {
    uint32_t cs;
    uint32_t irq; // DIO1
    uint32_t rst;
    uint32_t busy;
    uint32_t sck;
    uint32_t miso;
    uint32_t mosi;
};

// Thin wrapper around RadioLib's SX1262 driver: init + blocking send/receive.
// Board-specific pins (and any antenna-switch setup a board needs, e.g. the
// Cardputer Adv's CAP LoRa module) are the caller's job; this class only
// knows about the SX1262 radio itself.
class LoraRadio {
  public:
    explicit LoraRadio(const LoraPins &pins);

    // freqMHz must match on both ends -- and your region's LoRa allocation
    // (e.g. 869.525 in EU, 915.0 in US -- see gps-tracker-lora/README.md's
    // "Regulatory compliance" section for why 869.525, specifically, in the
    // EU).
    bool begin(float freqMHz);

    // Sets transmit power in dBm. begin() above leaves the radio at
    // RadioLib's own default (10 dBm) until this is called -- call it right
    // after a successful begin(), with the caller's actual desired power
    // (t-beam-new-arch drives this from configManagement's RuntimeConfig::
    // loraTxPowerDbm). Valid range is chip/region dependent; RadioLib
    // returns an error (logged, not asserted) rather than transmitting at
    // an unconfigured power if dbm is out of range for this module.
    void setOutputPower(int8_t dbm);

    // Configures duty-cycle enforcement: send() will refuse (return false,
    // logging why) rather than transmit a packet that would push this
    // radio's usage over dutyCyclePercent of windowMs, measured as a
    // rolling window -- ETSI EN 300 220's "duty cycle... over any one hour
    // period" is exactly this, hence the 1-hour default. Every send() after
    // this call shares the same budget; there's no way to exempt a
    // particular message type from it, on purpose (see
    // gps-tracker-lora/README.md). Not configured by default -- LoraRadio
    // doesn't know what regulatory region/band it's running in, so this is
    // opt-in, set once by the firmware (see LORA_DUTY_CYCLE_PERCENT in
    // t-beam/cardputer's config.h) right after begin(). dutyCyclePercent
    // <= 0 disables enforcement.
    void setDutyCycleLimit(float dutyCyclePercent, uint32_t windowMs = 3600000);

    // True if sending a len-byte packet right now would stay within the
    // configured duty-cycle budget. Always true if setDutyCycleLimit() was
    // never called. send() already checks this itself -- exposed mainly so
    // a caller can decide not to even attempt something (e.g. skip a
    // backoff/CAD dance it already knows will be rejected at the end).
    bool canTransmit(size_t len);

    // Time-on-air for a len-byte packet at the radio's *current* modulation
    // settings (SF/BW/CR/preamble), in milliseconds. This asks RadioLib/the
    // SX1262 itself, rather than recomputing the standard LoRa airtime
    // formula by hand a third time in this codebase (see LoraScanner.cpp
    // and gps-tracker-lora/README.md's "SX1262 init" section for the first
    // two) -- guaranteed to match reality even if SF/BW/CR ever change,
    // which a hand-rolled formula copy would silently stop doing.
    uint32_t getTimeOnAirMs(size_t len);

    bool send(const uint8_t *data, size_t len);

    // Blocks up to timeoutMs waiting for one packet. Returns the number of
    // bytes received (0 on timeout/error). getLastRssi() is only valid
    // after a non-zero return.
    size_t receive(uint8_t *buf, size_t bufLen, uint32_t timeoutMs);

    // Channel Activity Detection: briefly listens for an in-progress LoRa
    // preamble on our frequency/settings (blocks for a few LoRa symbols'
    // worth of time -- well under 10ms in our config, not a receive-length
    // wait). Returns true if the channel is currently busy (someone else is
    // mid-transmission -- don't transmit, you'd collide with them), false if
    // it looks clear. This is listen-before-talk, the same technique
    // Meshtastic uses before every transmission (see
    // RadioLibInterface::isChannelActive() / SX126x::scanChannel()) --
    // unlike a receive() timeout, it only tells you about *right now*, so
    // callers should still leave room for the case where a transmission
    // starts immediately after this check returns clear.
    bool isChannelActive();

    float getLastRssi() const { return lastRssi_; }

  private:
    uint32_t airtimeUsedMs() const;
    void recordAirtime(uint32_t airtimeMs);

    LoraPins pins_;
    Module module_;
    SX1262 radio_;
    float lastRssi_ = 0;

    float dutyCyclePercent_ = 0; // <= 0 means "not configured, no limit"
    uint32_t dutyCycleWindowMs_ = 3600000;

    // Fixed-capacity log of recent transmissions, scanned (not physically
    // pruned) on every check -- simpler than maintaining a true FIFO, and
    // 1024 entries is well above this library's current realistic cadence
    // (poll replies and occasional config pushes, all either
    // human-triggered or bounded by scan()'s own window). Worth being
    // honest about the failure direction if that assumption is ever wrong:
    // once full, a new entry overwrites the oldest one regardless of
    // whether that oldest entry is still inside the rolling window, which
    // would make airtimeUsedMs() *undercount* real usage -- the unsafe
    // direction (it could let canTransmit() approve a send that would
    // actually push over budget), not the safe one. This is fine as long
    // as real traffic stays well under capacity/hour, which is the case
    // for everything currently in this library, but it's not a hard
    // guarantee against some future caller transmitting much more often
    // than today's message types do -- e.g. periodic GPS-location
    // broadcasts, if that ever gets added here, would need this revisited.
    static constexpr size_t kAirtimeLogCapacity = 1024;
    struct AirtimeEntry {
        uint32_t atMs;
        uint32_t airtimeMs;
    };
    AirtimeEntry airtimeLog_[kAirtimeLogCapacity] = {};
    size_t airtimeLogNext_ = 0;  // next slot to overwrite
    size_t airtimeLogCount_ = 0; // valid entries so far, saturates at capacity
};
