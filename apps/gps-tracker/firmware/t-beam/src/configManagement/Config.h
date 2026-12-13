#pragma once

// Compile-time defaults and protocol/regulatory-fixed constants for this
// T-Beam. Two different kinds of values live here, and it matters which is
// which:
//
//   - WIFI_*/MQTT_*/REPORT_INTERVAL_MS/LORA_TX_POWER_DBM are just
//     *first-boot defaults*: ConfigStore::begin() (see ConfigStore.h) loads
//     these once, then whatever's persisted in NVS -- from a LoRa config
//     push today, a future MQTT-triggered update later -- wins from then
//     on and survives reboots. Editing these here only affects a device
//     that hasn't been provisioned yet.
//   - LORA_FREQUENCY_MHZ/LORA_DUTY_CYCLE_PERCENT/LORA_SHARED_KEY/
//     LORA_RESPONSE_RETRIES* are compile-time-only, always -- never read
//     into RuntimeConfig, never NVS-overridable. They're either a
//     regulatory pair that has to match the frequency actually being
//     transmitted on, or a shared secret every device needs baked in
//     identically to talk to each other; neither is safe to let a remote
//     config push change.
//
// Edit before flashing. Each T-Beam Supreme is expected to join a
// different hotspot, so this file is per-device and not meant to be shared
// as-is between trackers.

#define WIFI_SSID "dummy"
#define WIFI_PASSWORD "dummy"

// gps-tracker-server's MQTT ingest (mosquitto). Set the host and credentials of your own broker.
#define MQTT_HOST "mqtt.example.com"
#define MQTT_PORT 1883
#define MQTT_USERNAME "cardputer"
#define MQTT_PASSWORD "CHANGE_ME"

// Tracker ID is not set here -- it's auto-generated on first boot as a
// 4-letter label derived from the device's MAC (see
// configManagement/ConfigStore.cpp's trackerLabelFromMac()) and persisted
// to flash. It becomes part of the publish topic: trackers/{trackerId}/location.

// How often to send a location report, in milliseconds. First-boot default
// only -- see the file comment above.
#define REPORT_INTERVAL_MS 10000

// LoRa TX power, in dBm. First-boot default only -- see the file comment
// above. 22 dBm matches real Meshtastic firmware on this exact hardware
// ("Final Tx power: 22 dBm" in its own boot log) and is within the 27 dBm
// ceiling for the 869.4-869.65MHz sub-band LORA_FREQUENCY_MHZ below sits
// in -- see gps-tracker-lora/README.md's "Regulatory compliance" section.
// If LORA_FREQUENCY_MHZ ever changes to a band with a lower power ceiling,
// this default (and any NVS-persisted override already on a device) needs
// revisiting too.
#define LORA_TX_POWER_DBM 22

// LoRa device-discovery (gps-tracker-lora). Must match on every device that
// should discover each other, and match your region's actual LoRa
// allocation -- these are NOT interchangeable knobs, and NOT
// runtime-configurable -- see the file comment above. 869.525 is the center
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
// device (polls, replies, retries, config pushes) shares this one
// budget; see gps-tracker-lora/README.md's "Regulatory compliance" section
// for the mechanism and why it has no per-message-type opt-out.
#define LORA_DUTY_CYCLE_PERCENT 1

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
// gps-tracker-lora's LoraScanner::setResponseRetries()). Only meaningful on
// a board that answers polls (currently t-beam, via listenAndHandle()).
// 0 retries = send each reply once (original behavior). Each retry is a full
// duplicate of the same reply sent after its own random
// 0..LORA_RESPONSE_RETRY_INTERVAL_MS delay -- since this protocol has no
// return-trip ACK telling a responder whether its reply was received,
// retries are unconditional, blind redundancy: more copies means better odds
// at least one lands in the scanner's window without colliding with another
// tracker's reply, at the cost of more airtime per poll answered.
#define LORA_RESPONSE_RETRIES 1
#define LORA_RESPONSE_RETRY_INTERVAL_MS 1000
