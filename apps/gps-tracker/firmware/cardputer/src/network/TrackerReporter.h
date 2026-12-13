#pragma once

#include <Arduino.h>
#include <PubSubClient.h>
#include <WiFiClient.h>
#include <atomic>
#include <freertos/FreeRTOS.h>
#include <freertos/semphr.h>

struct TrackerConfig {
    const char *wifiSsid;
    const char *wifiPassword;
    const char *mqttHost;
    uint16_t mqttPort;
    const char *mqttUsername;
    const char *mqttPassword;
};

// Connects to WiFi and an MQTT broker, and publishes location reports to
// trackers/{trackerId}/location as JSON, matching gps-tracker-server's MQTT
// ingest format.
class TrackerReporter {
public:
    explicit TrackerReporter(const TrackerConfig &config);

    // Resolves trackerId() first: a previously stored/set ID from flash, or
    // else a 4-letter label derived from this device's MAC. Then makes one
    // bounded attempt each at WiFi and MQTT (kWifiConnectTimeoutMs /
    // kMqttConnectTimeoutMs in TrackerReporter.cpp) -- never blocks
    // indefinitely, so callers can rely on begin() returning even if the
    // stored/compiled-in credentials are stale or the broker's unreachable;
    // loop() keeps retrying afterwards.
    void begin();

    // Call on every loop() iteration. Reconnects WiFi/MQTT as needed
    // (bounded attempts, same as begin() -- never blocks indefinitely) and
    // pumps the MQTT client.
    void loop();

    // Publishes {"lat":...,"lon":...} to trackers/{trackerId}/location.
    bool reportLocation(double lat, double lon);

    // Auto-generated 4-letter label on first boot (from the device's MAC),
    // or whatever setTrackerId() last stored. Returns a copy (not a
    // reference) taken under trackerIdMutex_ -- on t-beam, this is read on
    // every LoRa listenAndHandle() call from one task while a received
    // config push can rewrite it from another (see NetworkTask.h), so a
    // plain reference here would risk the caller reading a String mid-
    // mutation. Cheap either way: this is a 4-16 byte label, not a hot-path
    // allocation concern.
    String trackerId() const;

    // Overrides the tracker ID and persists it to flash (NVS) so it
    // survives reboots. Meant for the Cardputer admin module to call once
    // it can push a device ID over LoRa.
    void setTrackerId(const String &id);

    // Overrides the WiFi SSID/password and persists them to flash (NVS,
    // same "tracker" namespace as trackerId), overriding config.h's
    // WIFI_SSID/WIFI_PASSWORD from then on (persisted credentials win over
    // the compiled-in ones on every future begin(), including after a
    // reboot). Disconnects any current WiFi session immediately so a stale
    // connection under the old credentials doesn't linger and mask that the
    // new ones haven't actually been tried yet -- the next tryConnectWifi()
    // call (from loop() or begin()) picks up the new credentials. Meant for
    // the Cardputer admin module's LoRa config-push (see gps-tracker-lora's
    // LoraScanner::pushConfig()/listenAndHandle()).
    void setWifiCredentials(const String &ssid, const String &password);

    // Bounded-timeout connect attempt using the current WiFi credentials
    // (whatever setWifiCredentials()/config.h most recently set). Gives up
    // and returns false after timeoutMs rather than retrying forever. Used
    // both internally (begin()/loop(), with kWifiConnectTimeoutMs) and
    // directly by callers reacting to a just-applied config (e.g. a LoRa
    // config-push) who want their own timeout and real success/failure
    // feedback instead of a silent background retry.
    bool tryConnectWifi(uint32_t timeoutMs);

    // Reflects mqttClient_.connected() as of the end of the most recent
    // loop() call. Backed by an atomic rather than calling into
    // mqttClient_ directly, since PubSubClient itself isn't safe to touch
    // from a task other than whichever one calls loop()/reportLocation()
    // (see NetworkTask.h on t-beam) -- this lets any task check connection
    // status (e.g. for a status display) without touching mqttClient_ at
    // all.
    bool isMqttConnected() const { return mqttConnected_.load(std::memory_order_relaxed); }

private:
    // Bounded-timeout MQTT connect attempt, same shape as tryConnectWifi():
    // retries (2s apart) until connected or timeoutMs elapses, then returns
    // whichever it was. Private -- unlike WiFi, nothing outside this class
    // needs its own MQTT connect attempt today.
    bool connectMqtt(uint32_t timeoutMs);
    void loadOrGenerateTrackerId();
    void loadWifiCredentials();

    TrackerConfig config_;
    WiFiClient wifiClient_;
    PubSubClient mqttClient_;
    std::atomic<bool> mqttConnected_{false};
    mutable SemaphoreHandle_t trackerIdMutex_;
    String trackerId_;
    String wifiSsid_;
    String wifiPassword_;
};

// Deterministic 6-uppercase-letter label derived from the device's factory
// MAC (efuse), e.g. "QXVTMK". Same device always yields the same label.
String trackerLabelFromMac();
