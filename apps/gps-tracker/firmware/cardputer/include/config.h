#pragma once

// Edit these before flashing.

#define WIFI_SSID "dummy"
#define WIFI_PASSWORD "dummy"

// gps-tracker-server's MQTT ingest (mosquitto). Set the host and credentials of your own broker.
#define MQTT_HOST "mqtt.example.com"
#define MQTT_PORT 1883
#define MQTT_USERNAME "cardputer"
#define MQTT_PASSWORD "CHANGE_ME"

// Tracker ID is not set here — it's auto-generated on first boot as a
// 4-letter label derived from the device's MAC (see
// ../../gps-tracker-common/src/TrackerReporter.cpp) and persisted to flash.
// It becomes part of the publish topic: trackers/{trackerId}/location.

// How often to send a location report, in milliseconds.
#define REPORT_INTERVAL_MS 10000

// Default LoRa TX power (dBm) suggested when creating a new tracker config
// (see newTrackerConfigFlow() in main.cpp) -- matches
// t-beam/src/configManagement/Config.h's own LORA_TX_POWER_DBM default so a
// freshly-created config starts at the same value a T-Beam would already be
// using out of the box.
#define LORA_TX_POWER_DBM 22

// Hardcoded position sent with every report until real GPS parsing is wired
// up. Defaults to Warsaw, matching gps-tracker-server's README example.
#define FIXED_LAT 52.2297
#define FIXED_LON 21.0122

// LoRa device-discovery (gps-tracker-lora). Must match on every device that
// should discover each other, and match your region's actual LoRa
// allocation -- these are NOT interchangeable knobs. 869.525 is the center
// of the middle of 3 official ETSI EN 300 220 channels in the EU's
// 869.4-869.65MHz sub-band (Meshtastic's own "EU_868" region -- see
// gps-tracker-lora/README.md's "Regulatory compliance" section for why
// that band specifically, not the more commonly seen 868.0-868.6MHz one).
// LORA_DUTY_CYCLE_PERCENT below is this band's other regulatory
// requirement -- both must be set consistently for this device to be
// operating legally, not just one or the other.
#define LORA_FREQUENCY_MHZ 869.525

// ETSI EN 300 220's duty-cycle cap for the 869.4-869.65MHz sub-band
// LORA_FREQUENCY_MHZ above is in: no more than this percent of any rolling
// 1-hour window may be spent transmitting. Passed to
// LoraRadio::setDutyCycleLimit() in setup() -- every LoRa send on this
// device (polls, config pushes, and any future packet types) shares this
// one budget; see gps-tracker-lora/README.md's "Regulatory compliance"
// section for the mechanism and why it has no per-message-type opt-out.
#define LORA_DUTY_CYCLE_PERCENT 10

// AES-256 key shared by every device that should discover each other over
// LoRa -- SAME 32 bytes on every board (see gps-tracker-lora/README.md for
// why this is "keep casual listeners out", not a hardened security
// boundary). Regenerate for a real deployment; this is scaffold-stage.
// All zeros in the public source: generate 32 random bytes per deployment
// (openssl rand -hex 32) and put the same key on every board.
#define LORA_SHARED_KEY                                                                                                        \
    { 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, \
      0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00 }

// Response retransmission for LoRa device-discovery replies (see
// gps-tracker-lora's LoraScanner::setResponseRetries()). Not used by this
// board today -- cardputer only calls scan() (initiator role), never
// listenAndRespond() -- kept here for parity with t-beam's config.h and in
// case this board ever answers polls too (the class doesn't assume only one
// side responds). 0 retries = send each reply once (original behavior).
#define LORA_RESPONSE_RETRIES 1
#define LORA_RESPONSE_RETRY_INTERVAL_MS 1000
