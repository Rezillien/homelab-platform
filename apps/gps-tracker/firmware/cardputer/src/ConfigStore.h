#pragma once

#include <Arduino.h>
#include <vector>

// Persists tracker configs built by the on-device menu as JSON files on
// LittleFS, ready to be sent over LoRa via pushConfigToDeviceFlow(). Also
// holds the GPS-reporting toggle (this board can optionally emulate a
// tracker itself; off by default).
namespace ConfigStore {

// Every field a saved config carries -- mirrors LoraScanner's
// TrackerConfigPush field-for-field (see gps-tracker-lora/src/LoraScanner.h
// for why the LoRa-only compile-time constants -- frequency, duty cycle,
// shared key -- aren't here), i.e. everything the T-Beam's RuntimeConfig
// can hold except those. trackerId also names the file
// (/configs/{trackerId}.json), unlike every other field here.
struct TrackerFullConfig {
    String trackerId;
    String ssid;
    String password;
    String mqttHost;
    uint16_t mqttPort = 0;
    String mqttUsername;
    String mqttPassword;
    uint32_t reportIntervalMs = 0;
    int8_t loraTxPowerDbm = 0;
    // Which gps-tracker-server preset team ("czerwony"/"zielony"/
    // "niebieski"/"zolty") this tracker should report itself as belonging
    // to -- empty means no team hint. Picked from a fixed menu (see
    // main.cpp's teamPickerFlow()), not free-typed, so this is always
    // either "" or one of the four preset IDs in practice. Pushed to the
    // T-Beam as part of the same LoRa config push as everything else here
    // (see TrackerConfigPush::team in LoraScanner.h).
    String team;
};

// Mounts LittleFS, formatting it on first boot / corruption.
void begin();

// Writes /configs/{config.trackerId}.json, overwriting any existing file
// for that trackerId. Returns false on filesystem error.
bool saveTrackerConfig(const TrackerFullConfig &config);

struct TrackerConfigSummary {
    String trackerId;
    String ssid;
};

// Enough to list and identify saved configs (id + which WiFi network they're
// for) without a full JSON parser -- we only ever read back files we wrote
// ourselves in saveTrackerConfig()'s fixed shape.
std::vector<TrackerConfigSummary> listTrackerConfigs();

// Reads back the full saved config for trackerId. Returns false if the file
// doesn't exist (outConfig untouched). outConfig.trackerId is always set to
// the trackerId argument on success -- the filename, not whatever might be
// stored inside the JSON, is this store's source of truth for a config's
// id (see saveTrackerConfig()).
bool loadTrackerConfig(const String &trackerId, TrackerFullConfig &outConfig);

// Deletes /configs/{trackerId}.json. Returns false if it didn't exist or
// couldn't be removed.
bool deleteTrackerConfig(const String &trackerId);

// Persisted in NVS (Preferences), default false.
bool isGpsReportingEnabled();
void setGpsReportingEnabled(bool enabled);

} // namespace ConfigStore
