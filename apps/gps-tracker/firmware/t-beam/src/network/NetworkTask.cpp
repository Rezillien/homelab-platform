#include "NetworkTask.h"

#include <WiFi.h>
#include <freertos/FreeRTOS.h>
#include <freertos/semphr.h>
#include <freertos/task.h>

#include "ConfigStore.h"
#include "GpsReader.h"

namespace {
TrackerReporter *reporterPtr = nullptr;

// Bounded WiFi-only attempt made right after a config change is detected.
// Deliberately much shorter than TrackerReporter's own steady-state
// kWifiConnectTimeoutMs (15s): the point of this one is fast, bounded
// user-visible feedback ("did the new credentials work"), not a guarantee
// of a fully-up connection -- that's what makes a config push land in "a
// few seconds" rather than tens of seconds. If WiFi comes up but MQTT
// doesn't within this window, that's fine: the very next loop() iteration
// keeps retrying MQTT the same as any other reconnect, and the status
// display already reflects MQTT separately from this result.
constexpr uint32_t kConfigApplyWifiTimeoutMs = 5000;

SemaphoreHandle_t configApplyStatusMutex = nullptr;
ConfigApplyStatus configApplyStatus;

void setConfigApplyPending()
{
    xSemaphoreTake(configApplyStatusMutex, portMAX_DELAY);
    configApplyStatus.pending = true;
    xSemaphoreGive(configApplyStatusMutex);
}

void setConfigApplyResult(bool connected)
{
    xSemaphoreTake(configApplyStatusMutex, portMAX_DELAY);
    configApplyStatus.pending = false;
    configApplyStatus.haveResult = true;
    configApplyStatus.connected = connected;
    configApplyStatus.resultAtMs = millis();
    xSemaphoreGive(configApplyStatusMutex);
}

// team deliberately isn't compared here: unlike every field that is, it
// doesn't affect WiFi/MQTT connectivity, so it doesn't need the
// applyConfig()+reconnect cycle this diff gates (see this file's doc and
// NetworkTask.h's note on loraTxPowerDbm for the same reasoning applied to
// a different field). reportLocation() below reads it straight from the
// same per-iteration snapshot() this diff check uses, no caching needed.
bool configsDiffer(const RuntimeConfig &a, const RuntimeConfig &b)
{
    return a.trackerId != b.trackerId || a.wifiSsid != b.wifiSsid || a.wifiPassword != b.wifiPassword ||
           a.mqttHost != b.mqttHost || a.mqttPort != b.mqttPort || a.mqttUsername != b.mqttUsername ||
           a.mqttPassword != b.mqttPassword;
}

void networkTaskBody(void *)
{
    RuntimeConfig lastApplied = ConfigStore::instance().snapshot();
    reporterPtr->applyConfig(lastApplied);
    reporterPtr->begin();

    unsigned long lastReport = 0;
    while (true) {
        // Passed into reporter.loop() below so any (re)connect wait it does
        // this iteration bails out the moment ConfigStore gets a newer
        // config than lastApplied, instead of running a stale attempt to
        // completion (up to 15s) before this loop even gets back around to
        // checking -- see TrackerReporter::loop()'s doc.
        auto configChanged = [&lastApplied]() { return configsDiffer(ConfigStore::instance().snapshot(), lastApplied); };

        reporterPtr->loop(configChanged);

        // One snapshot per iteration: read once (cheap, read-locked), reuse
        // for both the config-change check below and the report-interval
        // check further down.
        RuntimeConfig current = ConfigStore::instance().snapshot();

        if (configsDiffer(current, lastApplied)) {
            Serial.printf("NetworkTask: applying config -- trackerId=%s, ssid=\"%s\"\n", current.trackerId.c_str(),
                          current.wifiSsid.c_str());
            reporterPtr->applyConfig(current);
            lastApplied = current;

            setConfigApplyPending();
            bool connected = reporterPtr->tryConnectWifi(kConfigApplyWifiTimeoutMs);
            setConfigApplyResult(connected);
        }

        unsigned long now = millis();
        if (now - lastReport >= current.reportIntervalMs) {
            lastReport = now;
            GpsFix fix = getGpsFix();
            if (fix.hasFix) {
                reporterPtr->reportLocation(fix.lat, fix.lon, current.team);
            } else {
                Serial.printf("NetworkTask: skipping report, no GPS fix yet (%u satellites)\n", (unsigned)fix.satellites);
            }
        }

        // Cooperative pace: when WiFi/MQTT are both already connected,
        // reporter.loop() above is cheap (just mqttClient_.loop()), so
        // without a yield this task would spin tightly re-checking config/
        // the report timer far more often than either could ever need.
        // Small relative to reportIntervalMs and kConfigApplyWifiTimeoutMs,
        // so it doesn't meaningfully add to either -- and it's also the
        // outer bound on how long a config change can go unnoticed while
        // WiFi/MQTT are both already up and reporter.loop() has nothing to
        // wait on.
        vTaskDelay(pdMS_TO_TICKS(50));
    }
}
} // namespace

void startNetworkTask(TrackerReporter &reporter)
{
    reporterPtr = &reporter;
    configApplyStatusMutex = xSemaphoreCreateMutex();

    xTaskCreatePinnedToCore(networkTaskBody, "network", 8192, nullptr, 1, nullptr, 0);
}

void applyConfigPush(const TrackerConfigPush &config)
{
    // Full replacement, not a partial update -- config.h's file comment
    // ("Cardputer" section) documents this as a complete push, so every
    // RuntimeConfig field it carries overwrites whatever was there before,
    // not just the WiFi-related ones. loraTxPowerDbm isn't consumed by
    // NetworkTask (it drives the LoRa radio, not WiFi/MQTT) -- main.cpp's
    // loop() picks up a change there on its own, see its
    // lastAppliedTxPowerDbm check.
    ConfigStore::instance().update([&](RuntimeConfig &c) {
        c.trackerId = config.trackerId;
        c.wifiSsid = config.ssid;
        c.wifiPassword = config.password;
        c.mqttHost = config.mqttHost;
        c.mqttPort = config.mqttPort;
        c.mqttUsername = config.mqttUsername;
        c.mqttPassword = config.mqttPassword;
        c.reportIntervalMs = config.reportIntervalMs;
        c.loraTxPowerDbm = config.loraTxPowerDbm;
        c.team = config.team;
    });
    Serial.println("NetworkTask: config push written to ConfigStore -- network task will pick it up on its next tick");
}

ConfigApplyStatus getConfigApplyStatus()
{
    xSemaphoreTake(configApplyStatusMutex, portMAX_DELAY);
    ConfigApplyStatus copy = configApplyStatus;
    xSemaphoreGive(configApplyStatusMutex);
    return copy;
}
