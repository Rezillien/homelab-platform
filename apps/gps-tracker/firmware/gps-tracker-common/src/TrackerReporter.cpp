#include "TrackerReporter.h"

#include <Preferences.h>
#include <WiFi.h>

namespace {
constexpr char kPrefsNamespace[] = "tracker";
constexpr char kPrefsKey[] = "id";
constexpr char kWifiSsidKey[] = "wifi_ssid";
constexpr char kWifiPasswordKey[] = "wifi_pass";

// Bounds on begin()/loop()'s own connect attempts -- these used to be
// unbounded retry loops (while (WiFi.status() != WL_CONNECTED) { delay(500); }
// and the MQTT equivalent), which meant a device booting with stale/wrong
// WiFi credentials (e.g. persisted from a previous location) would hang in
// begin() forever: setup() never returned, loop() never ran, and since
// loop() is the only place that services a LoRa config-push
// (listenAndHandle(), see t-beam/src/main.cpp), there was no way to correct
// the credentials remotely -- only physically returning to where the old
// SSID is reachable would unstick it. Bounding both means begin() always
// returns and loop() always keeps running (and listening for a corrective
// config-push) even when nothing can currently connect.
constexpr uint32_t kWifiConnectTimeoutMs = 15000;
constexpr uint32_t kMqttConnectTimeoutMs = 15000;
} // namespace

String trackerLabelFromMac()
{
    uint64_t mac = ESP.getEfuseMac();
    uint32_t hash = static_cast<uint32_t>(mac) ^ static_cast<uint32_t>(mac >> 32);
    uint32_t code = hash % 308915776UL; // 26^6

    char label[7];
    for (int i = 5; i >= 0; --i) {
        label[i] = 'A' + (code % 26);
        code /= 26;
    }
    label[6] = '\0';

    return String(label);
}

TrackerReporter::TrackerReporter(const TrackerConfig &config)
    : config_(config), mqttClient_(wifiClient_), trackerIdMutex_(xSemaphoreCreateMutex()),
      wifiSsid_(config.wifiSsid), wifiPassword_(config.wifiPassword)
{
}

String TrackerReporter::trackerId() const
{
    xSemaphoreTake(trackerIdMutex_, portMAX_DELAY);
    String copy = trackerId_;
    xSemaphoreGive(trackerIdMutex_);
    return copy;
}

void TrackerReporter::loadOrGenerateTrackerId()
{
    Preferences prefs;
    prefs.begin(kPrefsNamespace, true);
    String stored = prefs.getString(kPrefsKey, "");
    prefs.end();

    String resolved = stored.length() > 0 ? stored : trackerLabelFromMac();

    xSemaphoreTake(trackerIdMutex_, portMAX_DELAY);
    trackerId_ = resolved;
    xSemaphoreGive(trackerIdMutex_);

    Serial.printf("Tracker ID: %s\n", resolved.c_str());
}

void TrackerReporter::setTrackerId(const String &id)
{
    xSemaphoreTake(trackerIdMutex_, portMAX_DELAY);
    trackerId_ = id;
    xSemaphoreGive(trackerIdMutex_);

    Preferences prefs;
    prefs.begin(kPrefsNamespace, false);
    prefs.putString(kPrefsKey, id);
    prefs.end();
}

void TrackerReporter::loadWifiCredentials()
{
    Preferences prefs;
    prefs.begin(kPrefsNamespace, true);
    String ssid = prefs.getString(kWifiSsidKey, "");
    String password = prefs.getString(kWifiPasswordKey, "");
    prefs.end();

    if (ssid.length() > 0) {
        wifiSsid_ = ssid;
        wifiPassword_ = password;
        Serial.printf("TrackerReporter: using persisted WiFi credentials for \"%s\" (overrides config.h)\n", ssid.c_str());
    }
}

void TrackerReporter::setWifiCredentials(const String &ssid, const String &password)
{
    wifiSsid_ = ssid;
    wifiPassword_ = password;

    Preferences prefs;
    prefs.begin(kPrefsNamespace, false);
    prefs.putString(kWifiSsidKey, ssid);
    prefs.putString(kWifiPasswordKey, password);
    prefs.end();

    Serial.printf("TrackerReporter: WiFi credentials updated for \"%s\", disconnecting to reconnect with them\n",
                  ssid.c_str());
    WiFi.disconnect();
}

bool TrackerReporter::tryConnectWifi(uint32_t timeoutMs)
{
    Serial.printf("Trying WiFi \"%s\" (bounded, %ums)...\n", wifiSsid_.c_str(), (unsigned)timeoutMs);
    WiFi.disconnect();
    WiFi.mode(WIFI_STA);
    WiFi.begin(wifiSsid_.c_str(), wifiPassword_.c_str());

    unsigned long deadline = millis() + timeoutMs;
    while (WiFi.status() != WL_CONNECTED && millis() < deadline) {
        delay(200);
    }

    bool connected = WiFi.status() == WL_CONNECTED;
    Serial.printf("Bounded WiFi connect %s\n", connected ? "succeeded" : "timed out");
    return connected;
}

bool TrackerReporter::connectMqtt(uint32_t timeoutMs)
{
    mqttClient_.setServer(config_.mqttHost, config_.mqttPort);
    String myId = trackerId();

    unsigned long deadline = millis() + timeoutMs;
    while (!mqttClient_.connected() && millis() < deadline) {
        Serial.printf("Connecting to MQTT broker %s:%d...\n", config_.mqttHost, config_.mqttPort);

        if (mqttClient_.connect(myId.c_str(), config_.mqttUsername, config_.mqttPassword)) {
            Serial.println("MQTT connected");
        } else if (millis() < deadline) {
            Serial.printf("MQTT connect failed, rc=%d, retrying in 2s\n", mqttClient_.state());
            delay(2000);
        }
    }

    bool connected = mqttClient_.connected();
    Serial.printf("Bounded MQTT connect %s\n", connected ? "succeeded" : "timed out");
    return connected;
}

void TrackerReporter::begin()
{
    loadOrGenerateTrackerId();
    loadWifiCredentials();
    if (tryConnectWifi(kWifiConnectTimeoutMs)) {
        connectMqtt(kMqttConnectTimeoutMs);
    }
}

void TrackerReporter::loop()
{
    if (WiFi.status() != WL_CONNECTED) {
        tryConnectWifi(kWifiConnectTimeoutMs);
    }
    if (WiFi.status() == WL_CONNECTED && !mqttClient_.connected()) {
        connectMqtt(kMqttConnectTimeoutMs);
    }
    mqttClient_.loop();

    // Single point of truth for isMqttConnected(), which callers on
    // another task may poll (e.g. a status display) without touching
    // mqttClient_ themselves -- see its doc in TrackerReporter.h.
    mqttConnected_.store(mqttClient_.connected(), std::memory_order_relaxed);
}

bool TrackerReporter::reportLocation(double lat, double lon)
{
    String topic = String("trackers/") + trackerId() + "/location";

    char payload[128];
    snprintf(payload, sizeof(payload), "{\"lat\":%.6f,\"lon\":%.6f}", lat, lon);

    bool ok = mqttClient_.publish(topic.c_str(), payload);
    Serial.printf("PUBLISH %s %s -> %s\n", topic.c_str(), payload, ok ? "ok" : "failed");
    return ok;
}
