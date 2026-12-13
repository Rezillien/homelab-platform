#include "LoraRadio.h"

#include <SPI.h>

LoraRadio::LoraRadio(const LoraPins &pins)
    : pins_(pins), module_(pins.cs, pins.irq, pins.rst, pins.busy), radio_(&module_)
{
}

bool LoraRadio::begin(float freqMHz)
{
    // T-Beam Supreme's and the Cardputer Adv's LoRa radios are both on SPI
    // pins other than this chip's power-on defaults, so this has to be set
    // explicitly before RadioLib's begin() talks to the module.
    SPI.begin(pins_.sck, pins_.miso, pins_.mosi, pins_.cs);

    // tcxoVoltage=1.8: both boards' reference configs (Meshtastic's
    // tbeam-s3-core and m5stack_cardputer_adv variant.h,
    // SX126X_DIO3_TCXO_VOLTAGE) specify 1.8V for this module's TCXO --
    // RadioLib's own default is 1.6V, which risks the crystal reference
    // never properly stabilizing.
    // power=10: RadioLib's own default, left as begin()'s starting point on
    // purpose -- the caller (t-beam-new-arch's main.cpp) calls
    // setOutputPower() right after this returns, driven by
    // configManagement's RuntimeConfig::loraTxPowerDbm (22 dBm by default,
    // matching real Meshtastic firmware on this same hardware, confirmed
    // from its own boot log: "Final Tx power: 22 dBm"). ~12dB of headroom
    // is the difference between a marginal link and a reliable one
    // depending on real distance/obstruction. 22 dBm is only legal at the
    // frequency Meshtastic's boot log was actually from, though -- see
    // gps-tracker-lora/README.md's "Regulatory compliance" section: EU
    // ETSI EN 300 220 caps 868.0-868.6MHz at 14 dBm, but 22 dBm is within
    // the 27 dBm ceiling for 869.4-869.65MHz, which is the actual band
    // freqMHz needs to be in (see LORA_FREQUENCY_MHZ in Config.h) for that
    // default to be compliant.
    int16_t state =
        radio_.begin(freqMHz, 125.0, 9, 7, RADIOLIB_SX126X_SYNC_WORD_PRIVATE, 10, 8, /*tcxoVoltage=*/1.8, false);
    if (state != RADIOLIB_ERR_NONE) {
        Serial.printf("LoraRadio: begin() failed, code %d\n", state);
        return false;
    }

    // Most SX1262 modules (including the T-Beam Supreme's onboard radio and
    // the Cardputer Adv's CAP LoRa module) wire DIO2 to drive the antenna
    // switch rather than using discrete GPIOs for it.
    radio_.setDio2AsRfSwitch(true);

    // Everything below is ported from Meshtastic's SX126xInterface.cpp --
    // confirmed against its actual boot log on this exact T-Beam Supreme
    // (which does transmit/receive correctly), none of it is RadioLib's
    // begin() default:

    // "Higher OCP limit for SX126x PA" per Meshtastic's own comment --
    // RadioLib/the chip's power-on default may clamp lower, which would
    // silently reduce actual transmit power without begin()/transmit()
    // ever reporting an error.
    radio_.setCurrentLimit(140.0);

    // "Safe to always do external RF switching with RADIOLIB_NC as it has
    // no effect" -- neither board defines discrete RXEN/TXEN pins (DIO2
    // handles the switch instead, set above), but Meshtastic calls this
    // unconditionally regardless.
    radio_.setRfSwitchPins(RADIOLIB_NC, RADIOLIB_NC);

    radio_.setRxBoostedGainMode(true);

    // Undocumented SX1262 register patch (Heltec/Semtech) for RX
    // sensitivity -- sets bit 0 of register 0x8B5. Not something RadioLib's
    // begin() applies on its own.
    if (module_.SPIsetRegValue(0x8B5, 0x01, 0, 0) != RADIOLIB_ERR_NONE) {
        Serial.println("LoraRadio: failed to apply 0x8B5 RX sensitivity patch");
    }

    return true;
}

void LoraRadio::setOutputPower(int8_t dbm)
{
    int16_t state = radio_.setOutputPower(dbm);
    if (state != RADIOLIB_ERR_NONE) {
        Serial.printf("LoraRadio: setOutputPower(%d) failed, code %d\n", dbm, state);
        return;
    }
    Serial.printf("LoraRadio: TX power set to %d dBm\n", dbm);
}

void LoraRadio::setDutyCycleLimit(float dutyCyclePercent, uint32_t windowMs)
{
    dutyCyclePercent_ = dutyCyclePercent;
    dutyCycleWindowMs_ = windowMs;
    Serial.printf("LoraRadio: duty-cycle limit set to %.1f%% over a %lums rolling window\n", dutyCyclePercent,
                  (unsigned long)windowMs);
}

uint32_t LoraRadio::getTimeOnAirMs(size_t len)
{
    // getTimeOnAir() returns microseconds.
    return (uint32_t)(radio_.getTimeOnAir(len) / 1000);
}

uint32_t LoraRadio::airtimeUsedMs() const
{
    uint32_t now = millis();
    uint32_t sum = 0;
    for (size_t i = 0; i < airtimeLogCount_; i++) {
        if (now - airtimeLog_[i].atMs <= dutyCycleWindowMs_) {
            sum += airtimeLog_[i].airtimeMs;
        }
    }
    return sum;
}

void LoraRadio::recordAirtime(uint32_t airtimeMs)
{
    airtimeLog_[airtimeLogNext_] = {millis(), airtimeMs};
    airtimeLogNext_ = (airtimeLogNext_ + 1) % kAirtimeLogCapacity;
    if (airtimeLogCount_ < kAirtimeLogCapacity) {
        airtimeLogCount_++;
    }
}

bool LoraRadio::canTransmit(size_t len)
{
    if (dutyCyclePercent_ <= 0) {
        return true; // setDutyCycleLimit() was never called -- no limit configured
    }
    uint32_t budgetMs = (uint32_t)((dutyCyclePercent_ / 100.0f) * dutyCycleWindowMs_);
    return airtimeUsedMs() + getTimeOnAirMs(len) <= budgetMs;
}

bool LoraRadio::send(const uint8_t *data, size_t len)
{
    // Checked before every single transmission, unconditionally -- there's
    // no per-message-type opt-out, on purpose, since a legal duty-cycle
    // budget is a property of the radio/device, not of any one message
    // type (see gps-tracker-lora/README.md's "Regulatory compliance"
    // section).
    if (!canTransmit(len)) {
        Serial.printf("LoraRadio: send() blocked -- a %u-byte packet would exceed the configured %.1f%% duty-cycle budget "
                      "over the last %lums, dropping this transmission\n",
                      (unsigned)len, dutyCyclePercent_, (unsigned long)dutyCycleWindowMs_);
        return false;
    }

    int16_t state = radio_.transmit(data, len);
    if (state != RADIOLIB_ERR_NONE) {
        Serial.printf("LoraRadio: transmit() failed, code %d\n", state);
        return false;
    }

    recordAirtime(getTimeOnAirMs(len));
    return true;
}

bool LoraRadio::isChannelActive()
{
    // scanChannel() puts the radio into CAD mode, blocks until the SX1262
    // reports a result, then restores it -- radio_.receive()/transmit() work
    // normally again right after this returns, no separate mode-restore
    // needed on our side.
    int16_t state = radio_.scanChannel();
    if (state == RADIOLIB_LORA_DETECTED) {
        return true;
    }
    if (state == RADIOLIB_CHANNEL_FREE) {
        return false;
    }
    // Unexpected error: fail open (report "clear") rather than risk a caller
    // waiting forever for a channel-busy condition that isn't real.
    Serial.printf("LoraRadio: scanChannel() error, code %d -- assuming channel clear\n", state);
    return false;
}

size_t LoraRadio::receive(uint8_t *buf, size_t bufLen, uint32_t timeoutMs)
{
    // len=0: use the length embedded in LoRa's explicit packet header
    // rather than asserting one (that's only needed for implicit-header
    // mode, which we don't use).
    int16_t state = radio_.receive(buf, 0, timeoutMs);
    if (state != RADIOLIB_ERR_NONE) {
        if (state != RADIOLIB_ERR_RX_TIMEOUT) {
            // Timeout is the expected outcome of most calls (nothing
            // arrived in the window) -- anything else means something
            // actually went wrong receiving a packet that did arrive.
            Serial.printf("LoraRadio: receive() error, code %d\n", state);
        }
        return 0;
    }

    lastRssi_ = radio_.getRSSI();
    size_t len = radio_.getPacketLength();
    return len > bufLen ? bufLen : len;
}
