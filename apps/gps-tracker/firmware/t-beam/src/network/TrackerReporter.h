#pragma once

#include <Arduino.h>
#include <PubSubClient.h>
#include <WiFiClient.h>
#include <atomic>
#include <freertos/FreeRTOS.h>
#include <freertos/semphr.h>
#include <functional>

#include "RuntimeConfig.h"

// Connects to WiFi and an MQTT broker, and publishes location reports to
// trackers/{trackerId}/location as JSON, matching gps-tracker-server's MQTT
// ingest format. Owns no persistence of its own -- configManagement's
// ConfigStore is the single source of truth for trackerId/WiFi/MQTT
// settings; this class only ever acts on whatever applyConfig() last gave
// it (see NetworkTask.cpp for who calls that and when).
class TrackerReporter {
  public:
    TrackerReporter();

    // Makes one bounded attempt each at WiFi and MQTT (kWifiConnectTimeoutMs
    // / kMqttConnectTimeoutMs in TrackerReporter.cpp) using whatever
    // applyConfig() last set -- never blocks indefinitely, so callers can
    // rely on this returning even if the current credentials are stale or
    // the broker's unreachable; loop() keeps retrying afterwards. Call once
    // from the network task, after an initial applyConfig().
    void begin();

    // Adopts trackerId/WiFi/MQTT settings from a ConfigStore snapshot.
    // Disconnects any current WiFi/MQTT session immediately so a stale
    // connection under the old settings doesn't linger and mask that the
    // new ones haven't actually been tried yet -- the next
    // tryConnectWifi()/loop() call picks them up. Safe to call repeatedly;
    // NetworkTask.cpp calls this once at startup and again whenever
    // ConfigStore reports a change.
    void applyConfig(const RuntimeConfig &config);

    // Call on every loop() iteration. Reconnects WiFi/MQTT as needed
    // (bounded attempts, same as begin() -- never blocks indefinitely) and
    // pumps the MQTT client.
    //
    // shouldAbort, if given, is checked between polling ticks inside any
    // (re)connect wait this call ends up doing -- if it returns true, the
    // in-progress attempt bails out immediately (treated as "not
    // connected") instead of running to its full timeout. NetworkTask.cpp
    // passes one that reports "ConfigStore has a newer config than what I
    // last applied," so a config push arriving mid-reconnect gets picked up
    // within one ~200ms tick instead of waiting out whatever stale attempt
    // was already in flight (up to 15s otherwise) -- see NetworkTask.cpp.
    void loop(const std::function<bool()> &shouldAbort = nullptr);

    // Publishes {"lat":...,"lon":...} (plus "team":"..." if team is
    // non-empty) to trackers/{trackerId}/location. team is passed in
    // fresh by the caller (NetworkTask.cpp, from its own per-iteration
    // ConfigStore snapshot) rather than cached here via applyConfig() --
    // unlike every field applyConfig() does cache, a team change doesn't
    // need a WiFi/MQTT reconnect to take effect, just to reach the next
    // report (see NetworkTask.cpp's configsDiffer doc).
    bool reportLocation(double lat, double lon, const String &team = String());

    // Returns a copy (not a reference) taken under trackerIdMutex_ -- on
    // t-beam, this is read on every LoRa listenAndHandle() call from one
    // task while applyConfig() can rewrite it from another (see
    // NetworkTask.h), so a plain reference here would risk the caller
    // reading a String mid-mutation.
    String trackerId() const;

    // Bounded-timeout connect attempt using the current WiFi credentials
    // (whatever applyConfig() most recently set). Gives up and returns
    // false after timeoutMs rather than retrying forever, or as soon as
    // shouldAbort() reports true (see loop()'s doc) -- whichever comes
    // first. Used both internally (begin()/loop(), with
    // kWifiConnectTimeoutMs, no abort check needed there since begin() runs
    // before anything else can change the config) and directly by
    // NetworkTask.cpp right after applying a just-changed config, with its
    // own short timeout and no shouldAbort (it's already chasing the
    // newest config at that point).
    bool tryConnectWifi(uint32_t timeoutMs, const std::function<bool()> &shouldAbort = nullptr);

    // Reflects mqttClient_.connected() as of the end of the most recent
    // loop() call. Backed by an atomic rather than calling into
    // mqttClient_ directly, since PubSubClient itself isn't safe to touch
    // from a task other than whichever one calls loop()/reportLocation()
    // (the network task, see NetworkTask.h) -- this lets any task check
    // connection status (e.g. for a status display) without touching
    // mqttClient_ at all.
    bool isMqttConnected() const { return mqttConnected_.load(std::memory_order_relaxed); }

  private:
    // Bounded-timeout MQTT connect attempt, same shape as tryConnectWifi():
    // retries (2s apart) until connected, timeoutMs elapses, or
    // shouldAbort() reports true, then returns whichever it was.
    bool connectMqtt(uint32_t timeoutMs, const std::function<bool()> &shouldAbort = nullptr);

    // PubSubClient::setCallback() only accepts a plain function pointer, not
    // a capturing lambda or std::function, so this has to be static -- there
    // being only one TrackerReporter instance in this firmware (main.cpp's
    // global `reporter`), it doesn't need `this` anyway. Fires for every
    // message on every subscribed topic; today that's only
    // trackers/{trackerId}/trigger-buzz (see connectMqtt()'s subscribe
    // call), so it just plays the buzz unconditionally rather than
    // inspecting topic/payload.
    static void handleMqttMessage(char *topic, uint8_t *payload, unsigned int length);

    WiFiClient wifiClient_;
    PubSubClient mqttClient_;
    std::atomic<bool> mqttConnected_{false};

    mutable SemaphoreHandle_t trackerIdMutex_;
    String trackerId_;

    String wifiSsid_;
    String wifiPassword_;
    String mqttHost_;
    uint16_t mqttPort_ = 0;
    String mqttUsername_;
    String mqttPassword_;
};
