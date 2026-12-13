#include <Arduino.h>
#include <WiFi.h>

#include "Buzzer.h"
#include "Config.h"
#include "ConfigStore.h"
#include "GpsReader.h"
#include "LoraPins.h"
#include "LoraRadio.h"
#include "LoraScanner.h"
#include "NetworkTask.h"
#include "PowerInit.h"
#include "SleepControl.h"
#include "StatusDisplay.h"
#include "TrackerReporter.h"

static TrackerReporter reporter;

static const uint8_t loraKey[] = LORA_SHARED_KEY;
static LoraRadio loraRadio(loraPins());
static LoraScanner loraScanner(loraRadio, loraKey);

static bool loraOk = false;
static bool havePolled = false;
static unsigned long lastPollAtMs = 0;

// Mirrors what setOutputPower() was last actually called with, so loop()
// can tell whether ConfigStore's loraTxPowerDbm has changed since (e.g.
// from a LoRa config push -- see applyConfigPush()) and needs re-applying.
// Unlike WiFi/MQTT settings, nothing else in this firmware re-reads
// loraTxPowerDbm after setup(): NetworkTask.cpp only manages WiFi/MQTT, so
// this radio setting is main.cpp's own responsibility to keep in sync.
static int8_t lastAppliedTxPowerDbm = 0;

void setup()
{
    Serial.begin(115200);
    delay(1000);

    // Boot indicator -- plain GPIO, no PMU rail dependency, so this can run
    // before setupPower(). Blocks for ~320ms; see Buzzer.h.
    playBootBeep();

    // Loads compile-time defaults (Config.h) + any NVS-persisted overrides
    // before anything else needs config -- see configManagement/ConfigStore.h.
    ConfigStore::instance().begin();

    // Must happen before setupStatusDisplay()/loraRadio.begin() -- the
    // OLED screen and the onboard SX1262 are each on a PMU rail that's off
    // at reset (see PowerInit.h).
    setupPower();

    setupStatusDisplay(); // shows "Booting... Boot #N" immediately

    setupGps(); // GNSS module's power rail (ALDO4) is also enabled by setupPower() above

    loraScanner.setResponseRetries(LORA_RESPONSE_RETRIES, LORA_RESPONSE_RETRY_INTERVAL_MS);
    loraOk = loraRadio.begin(LORA_FREQUENCY_MHZ);
    Serial.printf("LoRa radio init %s\n", loraOk ? "ok" : "FAILED -- device discovery won't work");
    if (loraOk) {
        // See LoraRadio::begin()'s comment for why this isn't part of
        // begin() itself -- driven by config so it's NVS-overridable like
        // everything else in RuntimeConfig, not just a fixed constant.
        lastAppliedTxPowerDbm = ConfigStore::instance().snapshot().loraTxPowerDbm;
        loraRadio.setOutputPower(lastAppliedTxPowerDbm);
    }
    // Regulatory requirement for this frequency, not optional -- see
    // LORA_DUTY_CYCLE_PERCENT's doc in Config.h.
    loraRadio.setDutyCycleLimit(LORA_DUTY_CYCLE_PERCENT);

    // Runs WiFi/MQTT/location-publish on its own task (core 0) from here
    // on -- see NetworkTask.h for why. reporter.begin() now happens inside
    // that task, not here, so loop() below can start listening for LoRa
    // packets immediately rather than waiting for WiFi/MQTT to settle.
    startNetworkTask(reporter);
}

void loop()
{
    // Edge-triggered: true only once per press, see PowerInit.h. Checked
    // first, before anything else this iteration might do, so a press is
    // acted on promptly rather than waiting out an in-progress LoRa listen.
    if (wasSleepButtonPressed()) {
        enterLightSleep(); // blocks until PWR is pressed again
    }

    // Drain whatever NMEA bytes are already buffered before anything below
    // might block for a while -- see GpsReader.h/setupGps() for why the RX
    // buffer is sized to tolerate that, but draining often still bounds how
    // much can pile up between drains. Then hand the latest fix to the
    // network task via a mutex-protected snapshot (see GpsReader.h) --
    // that task decides on its own timer when to actually publish; it
    // never reads TinyGPSPlus's internals directly.
    pumpGps();
    publishGpsFix();

    // Answer any LoRa scan poll from the Cardputer admin module, and apply
    // any config push addressed to us. listenAndHandle()'s default
    // (2000ms) timeout is used here -- see its doc in LoraScanner.h for why
    // it has to be that much larger than a poll's ~312ms time-on-air: it
    // has to cover the worst case among every message type this one call
    // might receive, and a config push can run to ~1144ms. Now that WiFi/
    // MQTT run on the network task (see NetworkTask.h), this is the
    // dominant cost of a loop() iteration here -- listening runs back-to-
    // back rather than once every up-to-~30s the way it did when a WiFi/
    // MQTT retry shared this same loop.
    pumpGps(); // drain again right before the long blocking call below
    LoraListenResult result = loraScanner.listenAndHandle(reporter.trackerId());
    if (result.event == LoraListenEvent::kAnsweredPoll) {
        havePolled = true;
        lastPollAtMs = millis();
    } else if (result.event == LoraListenEvent::kConfigReceived) {
        Serial.printf("main: config push received -- new trackerId=%s, ssid=\"%s\"\n", result.config.trackerId.c_str(),
                      result.config.ssid.c_str());

        // One-off feedback that the push was heard, before the network
        // task (on core 0) has had a chance to act on it.
        renderConfigReceived(result.config.trackerId, result.config.ssid);

        // Fire-and-forget: writes to ConfigStore and returns immediately --
        // no blocking wait here. The network task notices the change on
        // its own next tick (well under a second, even mid-reconnect --
        // see applyConfigPush()'s doc) and applies it in the background;
        // the periodic render below picks up the result via
        // getConfigApplyStatus() as soon as it's in, instead of this loop
        // freezing for it.
        applyConfigPush(result.config);
    }

    // Catches a loraTxPowerDbm change from any source (a LoRa config push
    // just above, or a future MQTT-triggered ConfigStore::update()) --
    // ConfigStore::snapshot() is a cheap read-locked struct copy, fine to
    // do every iteration. NetworkTask.cpp doesn't manage this setting (it's
    // a radio property, not WiFi/MQTT), so this is the only place it gets
    // re-applied after setup()'s initial call.
    if (loraOk) {
        int8_t currentTxPowerDbm = ConfigStore::instance().snapshot().loraTxPowerDbm;
        if (currentTxPowerDbm != lastAppliedTxPowerDbm) {
            loraRadio.setOutputPower(currentTxPowerDbm);
            lastAppliedTxPowerDbm = currentTxPowerDbm;
        }
    }

    static unsigned long lastRender = 0;
    if (millis() - lastRender >= 500) {
        lastRender = millis();
        StatusInfo info;
        info.trackerId = reporter.trackerId();
        info.team = ConfigStore::instance().snapshot().team;
        info.wifiConnected = WiFi.status() == WL_CONNECTED;
        info.wifiIp = WiFi.localIP().toString();
        info.mqttConnected = reporter.isMqttConnected();
        info.loraOk = loraOk;
        info.haveLastPoll = havePolled;
        info.lastPollAgoMs = havePolled ? millis() - lastPollAtMs : 0;
        info.batteryPercent = getBatteryPercent();
        info.gpsHasFix = hasGpsFix();
        info.gpsLat = gpsLatitude();
        info.gpsLon = gpsLongitude();
        info.gpsSatellites = gpsSatellites();

        ConfigApplyStatus cfgStatus = getConfigApplyStatus();
        info.haveConfigApplyResult = cfgStatus.haveResult;
        info.configApplyConnected = cfgStatus.connected;
        info.configApplyResultAgoMs = cfgStatus.haveResult ? millis() - cfgStatus.resultAtMs : 0;

        renderStatusDisplay(info);
    }
}
