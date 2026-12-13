#pragma once

#include <Arduino.h>

// Everything about this device's config that can change at runtime, as
// opposed to Config.h's compile-time-only regulatory/protocol values (LoRa
// frequency, duty cycle, shared key -- see Config.h's file comment for why
// those specifically never belong here). Plain data, copied freely --
// ConfigStore::snapshot() (see ConfigStore.h) returns one of these by
// value, so a reader never has to hold any lock while it works with the
// values.
struct RuntimeConfig {
    String trackerId;

    String wifiSsid;
    String wifiPassword;

    String mqttHost;
    uint16_t mqttPort = 0;
    String mqttUsername;
    String mqttPassword;

    // How often the network task publishes a location report, in ms.
    uint32_t reportIntervalMs = 0;

    // LoRa transmit power, in dBm -- see LoraRadio::setOutputPower().
    int8_t loraTxPowerDbm = 0;

    // Which gps-tracker-server preset team ("czerwony"/"zielony"/
    // "niebieski"/"zolty") this tracker reports itself as belonging to --
    // empty means no hint. Set by a LoRa config push (see LoraScanner.h's
    // TrackerConfigPush::team), read by TrackerReporter::reportLocation()
    // to include with every position report.
    String team;
};
