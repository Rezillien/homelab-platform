#include "TrackerReporter.h"

#include <WiFi.h>

#include "Buzzer.h"

namespace {
// Bounds on begin()/loop()'s own connect attempts -- see the class comment
// in TrackerReporter.h. Bounding both means begin() always returns and
// loop() always keeps running (and listening for a corrective config-push)
// even when nothing can currently connect.
constexpr uint32_t kWifiConnectTimeoutMs = 15000;
constexpr uint32_t kMqttConnectTimeoutMs = 15000;
} // namespace

TrackerReporter::TrackerReporter() : mqttClient_(wifiClient_), trackerIdMutex_(xSemaphoreCreateMutex())
{
    mqttClient_.setCallback(handleMqttMessage);
}

void TrackerReporter::handleMqttMessage(char *topic, uint8_t *payload, unsigned int length)
{
    (void)payload;
    (void)length;
    Serial.printf("MQTT message on %s -- buzzing\n", topic);
    playBuzz();
}

void TrackerReporter::applyConfig(const RuntimeConfig &config)
{
    xSemaphoreTake(trackerIdMutex_, portMAX_DELAY);
    trackerId_ = config.trackerId;
    xSemaphoreGive(trackerIdMutex_);

    wifiSsid_ = config.wifiSsid;
    wifiPassword_ = config.wifiPassword;
    mqttHost_ = config.mqttHost;
    mqttPort_ = config.mqttPort;
    mqttUsername_ = config.mqttUsername;
    mqttPassword_ = config.mqttPassword;

    Serial.printf("TrackerReporter: config applied -- trackerId=%s wifiSsid=\"%s\" mqttHost=%s:%u, disconnecting to "
                  "reconnect with them\n",
                  trackerId_.c_str(), wifiSsid_.c_str(), mqttHost_.c_str(), mqttPort_);

    mqttClient_.disconnect();
    WiFi.disconnect();
}

String TrackerReporter::trackerId() const
{
    xSemaphoreTake(trackerIdMutex_, portMAX_DELAY);
    String copy = trackerId_;
    xSemaphoreGive(trackerIdMutex_);
    return copy;
}

bool TrackerReporter::tryConnectWifi(uint32_t timeoutMs, const std::function<bool()> &shouldAbort)
{
    Serial.printf("Trying WiFi \"%s\" (bounded, %ums)...\n", wifiSsid_.c_str(), (unsigned)timeoutMs);
    WiFi.disconnect();
    WiFi.mode(WIFI_STA);
    WiFi.begin(wifiSsid_.c_str(), wifiPassword_.c_str());

    unsigned long deadline = millis() + timeoutMs;
    bool aborted = false;
    while (WiFi.status() != WL_CONNECTED && millis() < deadline) {
        if (shouldAbort && shouldAbort()) {
            aborted = true;
            break;
        }
        delay(200);
    }

    bool connected = WiFi.status() == WL_CONNECTED;
    Serial.printf("Bounded WiFi connect %s\n", connected ? "succeeded" : (aborted ? "aborted -- newer config pending" : "timed out"));
    return connected;
}

bool TrackerReporter::connectMqtt(uint32_t timeoutMs, const std::function<bool()> &shouldAbort)
{
    mqttClient_.setServer(mqttHost_.c_str(), mqttPort_);
    String myId = trackerId();

    unsigned long deadline = millis() + timeoutMs;
    bool aborted = false;
    while (!mqttClient_.connected() && millis() < deadline) {
        if (shouldAbort && shouldAbort()) {
            aborted = true;
            break;
        }

        Serial.printf("Connecting to MQTT broker %s:%d...\n", mqttHost_.c_str(), mqttPort_);
        if (mqttClient_.connect(myId.c_str(), mqttUsername_.c_str(), mqttPassword_.c_str())) {
            Serial.println("MQTT connected");

            // No persistent session (PubSubClient defaults to a clean
            // session), so this has to be redone on every successful
            // (re)connect, not just once -- see handleMqttMessage()'s doc.
            String buzzTopic = String("trackers/") + myId + "/trigger-buzz";
            if (mqttClient_.subscribe(buzzTopic.c_str())) {
                Serial.printf("Subscribed to %s\n", buzzTopic.c_str());
            } else {
                Serial.printf("Failed to subscribe to %s\n", buzzTopic.c_str());
            }
            break;
        }

        Serial.printf("MQTT connect failed, rc=%d, retrying in 2s\n", mqttClient_.state());
        // Same 2s retry gap as before, but in short ticks so a config
        // change can interrupt the wait instead of running it out first.
        unsigned long retryDeadline = millis() + 2000;
        while (millis() < retryDeadline && millis() < deadline) {
            if (shouldAbort && shouldAbort()) {
                aborted = true;
                break;
            }
            delay(200);
        }
        if (aborted)
            break;
    }

    bool connected = mqttClient_.connected();
    Serial.printf("Bounded MQTT connect %s\n", connected ? "succeeded" : (aborted ? "aborted -- newer config pending" : "timed out"));
    return connected;
}

void TrackerReporter::begin()
{
    if (tryConnectWifi(kWifiConnectTimeoutMs)) {
        connectMqtt(kMqttConnectTimeoutMs);
    }
}

void TrackerReporter::loop(const std::function<bool()> &shouldAbort)
{
    if (shouldAbort && shouldAbort()) {
        // A config change is already waiting -- don't spend any time on a
        // (re)connect attempt under credentials NetworkTask.cpp is about to
        // replace anyway; its caller applies the new config and makes its
        // own bounded attempt right after this returns.
        return;
    }

    if (WiFi.status() != WL_CONNECTED) {
        tryConnectWifi(kWifiConnectTimeoutMs, shouldAbort);
    }
    if (WiFi.status() == WL_CONNECTED && !mqttClient_.connected()) {
        connectMqtt(kMqttConnectTimeoutMs, shouldAbort);
    }
    mqttClient_.loop();

    // Single point of truth for isMqttConnected(), which callers on
    // another task may poll (e.g. a status display) without touching
    // mqttClient_ themselves -- see its doc in TrackerReporter.h.
    mqttConnected_.store(mqttClient_.connected(), std::memory_order_relaxed);
}

bool TrackerReporter::reportLocation(double lat, double lon, const String &team)
{
    String topic = String("trackers/") + trackerId() + "/location";

    String payload = "{\"lat\":" + String(lat, 6) + ",\"lon\":" + String(lon, 6);
    if (team.length() > 0) {
        // team is user-supplied (picked from the Cardputer's team menu,
        // ultimately just one of a handful of fixed preset IDs -- see
        // LoraScanner.h's TrackerConfigPush::team) but gets JSON-embedded
        // as-is, so it still needs escaping rather than assuming it's
        // already safe like the numeric lat/lon fields above.
        String escaped;
        escaped.reserve(team.length());
        for (unsigned int i = 0; i < team.length(); i++) {
            char c = team[i];
            if (c == '"' || c == '\\')
                escaped += '\\';
            escaped += c;
        }
        payload += ",\"team\":\"" + escaped + "\"";
    }
    payload += "}";

    bool ok = mqttClient_.publish(topic.c_str(), payload.c_str());
    Serial.printf("PUBLISH %s %s -> %s\n", topic.c_str(), payload.c_str(), ok ? "ok" : "failed");
    return ok;
}
