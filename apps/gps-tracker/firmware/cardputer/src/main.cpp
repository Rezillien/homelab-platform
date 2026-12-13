#include <Arduino.h>
#include <LoraRadio.h>
#include <LoraScanner.h>
#include <TrackerReporter.h>
#include <WiFi.h>
#include <vector>

#include "config.h"

#include "ConfigStore.h"
#include "LoraAntenna.h"
#include "LoraPins.h"
#include "keyboard/Keyboard.h"
#include "ui/Display.h"
#include "ui/Menu.h"
#include "ui/TextInput.h"

static TrackerConfig trackerConfig = {
    WIFI_SSID, WIFI_PASSWORD, MQTT_HOST, MQTT_PORT, MQTT_USERNAME, MQTT_PASSWORD,
};
static TrackerReporter reporter(trackerConfig);

static const uint8_t loraKey[] = LORA_SHARED_KEY;
static LoraRadio loraRadio(loraPins());
static LoraScanner loraScanner(loraRadio, loraKey);

// Mirrors gps-tracker-server's internal/game/game.go presetTeams IDs
// exactly (czerwony/zielony/niebieski/zolty) -- no shared code between
// this firmware and the Go backend, so this is duplicated deliberately,
// not an oversight (same pattern as e.g. the frontend's presetTeams.ts).
// Labels are the plain ASCII team IDs, not the accented Polish display
// names ("Żółty") shown elsewhere in the system -- this display's font
// isn't known to render non-ASCII reliably, and every other free-typed
// value in this UI (SSID, tracker ID) is already just plain ASCII.
static const char *kTeamIds[] = {"", "czerwony", "zielony", "niebieski", "zolty"};
static constexpr size_t kTeamCount = 5;

static void showBanner(const String &message, uint32_t durationMs = 1500)
{
    display.startWrite();
    display.fillScreen(TFT_BLACK);
    display.setTextColor(TFT_WHITE, TFT_BLACK);
    display.drawString(message, 4, 24);
    display.endWrite();
    delay(durationMs);
}

// Prompts for a numeric field via TextInput, pre-filled with defaultValue.
// ESC cancels (returns false, outValue untouched); an empty entry falls
// back to defaultValue (rather than saving 0) since TextInput's cursor
// starts after the pre-filled digits, so clearing them all is more likely a
// "leave it" gesture than a deliberate zero.
static bool numberInputFlow(const String &title, long defaultValue, long &outValue)
{
    TextInput input(&display, title, String(defaultValue), /*masked=*/false);
    String text;
    if (!input.run(text))
        return false;
    outValue = text.length() > 0 ? text.toInt() : defaultValue;
    return true;
}

// Lets the user pick one of the four preset teams, or "(none)" to clear it
// (see kTeamIds above), pre-selecting whichever currentTeam already is.
// ESC cancels (returns false, outTeam untouched).
static bool teamPickerFlow(const String &currentTeam, String &outTeam)
{
    std::vector<String> labels;
    int initial = 0;
    for (size_t i = 0; i < kTeamCount; i++) {
        labels.push_back(i == 0 ? "(none)" : kTeamIds[i]);
        if (currentTeam == kTeamIds[i])
            initial = (int)i;
    }
    Menu menu(&display, "Team", labels);
    int idx = menu.run(initial);
    if (idx < 0)
        return false;
    outTeam = kTeamIds[idx];
    return true;
}

// WiFi scan -> pick SSID -> password -> tracker ID -> MQTT host/port/
// username/password -> report interval -> LoRa TX power -> write
// /configs/{trackerId}.json. Cancel (ESC) at any step aborts back to the
// caller (manageConfigsFlow()) without saving. MQTT/report/TX-power fields
// default to config.h's own values so accepting every prompt as-is
// reproduces this board's compiled-in defaults.
static void newTrackerConfigFlow()
{
    display.startWrite();
    display.fillScreen(TFT_BLACK);
    display.setTextColor(TFT_WHITE, TFT_BLACK);
    display.drawString("Scanning WiFi...", 2, 2);
    display.endWrite();

    int n = WiFi.scanNetworks();
    if (n <= 0) {
        showBanner("No networks found");
        return;
    }

    std::vector<String> ssids;
    for (int i = 0; i < n; i++) {
        ssids.push_back(WiFi.SSID(i));
    }
    WiFi.scanDelete();

    Menu ssidMenu(&display, "Select WiFi", ssids);
    int idx = ssidMenu.run();
    if (idx < 0)
        return;

    ConfigStore::TrackerFullConfig config;
    config.ssid = ssids[idx];

    TextInput passwordInput(&display, "Password for " + config.ssid, "", /*masked=*/false);
    if (!passwordInput.run(config.password))
        return;

    String defaultId = trackerLabelFromMac();
    TextInput idInput(&display, "Tracker ID", defaultId, /*masked=*/false);
    if (!idInput.run(config.trackerId))
        return;
    if (config.trackerId.length() == 0)
        config.trackerId = defaultId;

    TextInput hostInput(&display, "MQTT host", MQTT_HOST, /*masked=*/false);
    if (!hostInput.run(config.mqttHost))
        return;

    long mqttPort;
    if (!numberInputFlow("MQTT port", MQTT_PORT, mqttPort))
        return;
    config.mqttPort = (uint16_t)mqttPort;

    TextInput mqttUserInput(&display, "MQTT username", MQTT_USERNAME, /*masked=*/false);
    if (!mqttUserInput.run(config.mqttUsername))
        return;

    TextInput mqttPasswordInput(&display, "MQTT password", MQTT_PASSWORD, /*masked=*/false);
    if (!mqttPasswordInput.run(config.mqttPassword))
        return;

    long reportIntervalMs;
    if (!numberInputFlow("Report interval (ms)", REPORT_INTERVAL_MS, reportIntervalMs))
        return;
    config.reportIntervalMs = (uint32_t)reportIntervalMs;

    long txPowerDbm;
    if (!numberInputFlow("LoRa TX power (dBm)", LORA_TX_POWER_DBM, txPowerDbm))
        return;
    config.loraTxPowerDbm = (int8_t)txPowerDbm;

    if (!teamPickerFlow("", config.team))
        return;

    if (ConfigStore::saveTrackerConfig(config)) {
        showBanner("Saved /configs/" + config.trackerId + ".json");
    } else {
        showBanner("Save failed");
    }
}

// Lets the user pick one field of an existing config and overwrite it.
// Loops so more than one field can be edited in a single visit; ESC on the
// field-picker returns to the caller (the config's action menu).
// Editing "Tracker ID" renames the underlying file (trackerId is the
// filename) -- since the trackerId this function was called with no longer
// names a file after that succeeds, it returns immediately afterward rather
// than looping back around on a now-stale id.
static void editConfigFlow(const String &trackerId)
{
    while (true) {
        ConfigStore::TrackerFullConfig config;
        if (!ConfigStore::loadTrackerConfig(trackerId, config)) {
            showBanner("Failed to read config");
            return;
        }

        std::vector<String> fields = {
            "SSID: " + config.ssid,
            "Password: " + config.password,
            "MQTT host: " + config.mqttHost,
            "MQTT port: " + String(config.mqttPort),
            "MQTT username: " + config.mqttUsername,
            "MQTT password: " + config.mqttPassword,
            "Report interval: " + String(config.reportIntervalMs) + "ms",
            "LoRa TX power: " + String(config.loraTxPowerDbm) + "dBm",
            "Team: " + (config.team.length() > 0 ? config.team : "(none)"),
            "Tracker ID: " + trackerId,
        };
        Menu fieldMenu(&display, "Edit " + trackerId, fields);
        int idx = fieldMenu.run();
        if (idx < 0)
            return; // ESC: back to the action menu

        if (idx == 0) {
            TextInput input(&display, "SSID", config.ssid, /*masked=*/false);
            String newValue;
            if (input.run(newValue) && newValue.length() > 0) {
                config.ssid = newValue;
                showBanner(ConfigStore::saveTrackerConfig(config) ? "Saved" : "Save failed");
            }
        } else if (idx == 1) {
            TextInput input(&display, "Password for " + config.ssid, config.password, /*masked=*/false);
            String newValue;
            if (input.run(newValue)) {
                config.password = newValue;
                showBanner(ConfigStore::saveTrackerConfig(config) ? "Saved" : "Save failed");
            }
        } else if (idx == 2) {
            TextInput input(&display, "MQTT host", config.mqttHost, /*masked=*/false);
            String newValue;
            if (input.run(newValue) && newValue.length() > 0) {
                config.mqttHost = newValue;
                showBanner(ConfigStore::saveTrackerConfig(config) ? "Saved" : "Save failed");
            }
        } else if (idx == 3) {
            long newPort;
            if (numberInputFlow("MQTT port", config.mqttPort, newPort)) {
                config.mqttPort = (uint16_t)newPort;
                showBanner(ConfigStore::saveTrackerConfig(config) ? "Saved" : "Save failed");
            }
        } else if (idx == 4) {
            TextInput input(&display, "MQTT username", config.mqttUsername, /*masked=*/false);
            String newValue;
            if (input.run(newValue)) {
                config.mqttUsername = newValue;
                showBanner(ConfigStore::saveTrackerConfig(config) ? "Saved" : "Save failed");
            }
        } else if (idx == 5) {
            TextInput input(&display, "MQTT password", config.mqttPassword, /*masked=*/false);
            String newValue;
            if (input.run(newValue)) {
                config.mqttPassword = newValue;
                showBanner(ConfigStore::saveTrackerConfig(config) ? "Saved" : "Save failed");
            }
        } else if (idx == 6) {
            long newInterval;
            if (numberInputFlow("Report interval (ms)", config.reportIntervalMs, newInterval)) {
                config.reportIntervalMs = (uint32_t)newInterval;
                showBanner(ConfigStore::saveTrackerConfig(config) ? "Saved" : "Save failed");
            }
        } else if (idx == 7) {
            long newTxPower;
            if (numberInputFlow("LoRa TX power (dBm)", config.loraTxPowerDbm, newTxPower)) {
                config.loraTxPowerDbm = (int8_t)newTxPower;
                showBanner(ConfigStore::saveTrackerConfig(config) ? "Saved" : "Save failed");
            }
        } else if (idx == 8) {
            String newTeam;
            if (teamPickerFlow(config.team, newTeam)) {
                config.team = newTeam;
                showBanner(ConfigStore::saveTrackerConfig(config) ? "Saved" : "Save failed");
            }
        } else if (idx == 9) {
            TextInput idInput(&display, "Tracker ID", trackerId, /*masked=*/false);
            String newId;
            if (idInput.run(newId) && newId.length() > 0 && newId != trackerId) {
                config.trackerId = newId;
                if (ConfigStore::saveTrackerConfig(config)) {
                    ConfigStore::deleteTrackerConfig(trackerId); // trackerId is the old filename -- drop it, not a second config
                    showBanner("Renamed to " + newId);
                } else {
                    showBanner("Save failed");
                }
                return; // trackerId no longer names a file either way -- don't loop back on it
            }
        }
    }
}

// Copies an existing config (every field) to a new tracker ID (asked via a
// text field, defaulting to a fresh MAC-derived suggestion the same way
// "New tracker config" does). ESC cancels without creating anything. Like
// every other save in this app, an ID that collides with an existing one
// silently overwrites it -- same as "New tracker config".
static void copyConfigFlow(const String &sourceTrackerId)
{
    ConfigStore::TrackerFullConfig config;
    if (!ConfigStore::loadTrackerConfig(sourceTrackerId, config)) {
        showBanner("Failed to read config");
        return;
    }

    TextInput idInput(&display, "Copy " + sourceTrackerId + " as", trackerLabelFromMac(), /*masked=*/false);
    String newId;
    if (!idInput.run(newId) || newId.length() == 0)
        return; // ESC or empty: cancel

    if (newId == sourceTrackerId) {
        showBanner("Pick a different ID");
        return;
    }

    config.trackerId = newId;
    showBanner(ConfigStore::saveTrackerConfig(config) ? "Copied to " + newId : "Copy failed");
}

// Lists saved configs (id + WiFi SSID) with a "+ New config" entry always
// first, so creating a config lives here instead of as its own main-menu
// item; selecting an existing entry opens an Edit/Copy/Delete action menu.
// ESC at any step backs out one level. Loops back to the (refreshed) list
// after any action so several can be handled in a single visit.
static void manageConfigsFlow()
{
    while (true) {
        auto configs = ConfigStore::listTrackerConfigs();

        std::vector<String> labels = {"+ New config"};
        for (auto &c : configs) {
            labels.push_back(c.trackerId + " (" + c.ssid + ")");
        }

        Menu listMenu(&display, "Manage configs", labels);
        int idx = listMenu.run();
        if (idx < 0)
            return; // ESC: back to main menu

        if (idx == 0) {
            newTrackerConfigFlow();
            continue; // refresh the list with whatever was just saved
        }

        const String trackerId = configs[idx - 1].trackerId;
        std::vector<String> actions = {"Edit", "Copy", "Delete"};
        Menu actionMenu(&display, trackerId, actions);
        int action = actionMenu.run();

        if (action == 0) {
            editConfigFlow(trackerId);
        } else if (action == 1) {
            copyConfigFlow(trackerId);
        } else if (action == 2) {
            std::vector<String> confirmOptions = {"Cancel", "Delete " + trackerId};
            Menu confirmMenu(&display, "Delete " + trackerId + "?", confirmOptions);
            if (confirmMenu.run() == 1) {
                showBanner(ConfigStore::deleteTrackerConfig(trackerId) ? "Deleted " + trackerId : "Delete failed");
            }
        }
        // action == -1 (ESC on the action menu): loop back around to the list.
    }
}

// Lets the user pick a saved config and pushes it (every field -- see
// ConfigStore::TrackerFullConfig) over LoRa to destinationId (the ID the
// target device is currently broadcasting -- see scanForTrackersFlow()).
// The destination ID travels inside the encrypted packet itself, so only the
// T-Beam whose current tracker ID matches it is meant to apply the config;
// everyone else on the shared channel should ignore it. ESC at either step
// backs out without sending.
static void pushConfigToDeviceFlow(const String &destinationId)
{
    auto configs = ConfigStore::listTrackerConfigs();
    if (configs.empty()) {
        showBanner("No configs saved");
        return;
    }

    std::vector<String> labels;
    for (auto &c : configs) {
        labels.push_back(c.trackerId + " (" + c.ssid + ")");
    }

    Menu configMenu(&display, "Send config to " + destinationId, labels);
    int idx = configMenu.run();
    if (idx < 0)
        return; // ESC: back to the results list

    const String trackerId = configs[idx].trackerId;
    ConfigStore::TrackerFullConfig config;
    if (!ConfigStore::loadTrackerConfig(trackerId, config)) {
        showBanner("Failed to read config");
        return;
    }

    display.startWrite();
    display.fillScreen(TFT_BLACK);
    display.setTextColor(TFT_WHITE, TFT_BLACK);
    display.drawString("Sending to " + destinationId + "...", 2, 2);
    display.endWrite();

    TrackerConfigPush push;
    push.ssid = config.ssid;
    push.password = config.password;
    push.trackerId = config.trackerId;
    push.mqttHost = config.mqttHost;
    push.mqttPort = config.mqttPort;
    push.mqttUsername = config.mqttUsername;
    push.mqttPassword = config.mqttPassword;
    push.reportIntervalMs = config.reportIntervalMs;
    push.loraTxPowerDbm = config.loraTxPowerDbm;
    push.team = config.team;

    bool ok = loraScanner.pushConfig(destinationId, push);
    showBanner(ok ? "Sent to " + destinationId : "Send failed");
}

// Broadcasts an encrypted LoRa poll, lists whoever answers (with RSSI).
// Selecting a result opens pushConfigToDeviceFlow() to send it a saved
// config; ESC on the results list returns to the main menu.
static void scanForTrackersFlow()
{
    display.startWrite();
    display.fillScreen(TFT_BLACK);
    display.setTextColor(TFT_WHITE, TFT_BLACK);
    display.drawString("Scanning LoRa...", 2, 2);
    display.endWrite();

    // 6000ms -- see LoraScanner.h: needs enough margin for a responder's
    // poll-check cadence + a wide (0-3000ms) reply backoff + reply
    // time-on-air to reliably land inside this window. The backoff is wide
    // on purpose -- with 2+ trackers replying to the same poll, a narrow
    // backoff window makes their replies collide on-air almost every time
    // (see LoraScanner.cpp), which is why scans used to never turn up more
    // than one tracker even with several in range.
    auto devices = loraScanner.scan(6000);
    if (devices.empty()) {
        showBanner("No trackers found");
        return;
    }

    std::vector<String> labels;
    for (auto &d : devices) {
        labels.push_back(d.id + " (" + String((int)d.rssi) + "dBm)");
    }

    while (true) {
        Menu resultsMenu(&display, "Trackers found", labels);
        int idx = resultsMenu.run();
        if (idx < 0)
            return; // ESC: back to the main menu

        pushConfigToDeviceFlow(devices[idx].id);
        // Loop back to the same results list either way, so another device
        // can be picked (or this one retried) without rescanning.
    }
}

// Runs TrackerReporter's WiFi+MQTT loop against config.h's hardcoded
// credentials until ESC is pressed. Note: the initial connect blocks (same
// as gps-tracker/t-beam) -- if config.h's WIFI_SSID isn't reachable, this
// won't return until it is. Off by default for exactly that reason.
static void runGpsReporting()
{
    display.startWrite();
    display.fillScreen(TFT_BLACK);
    display.setTextColor(TFT_WHITE, TFT_BLACK);
    display.drawString("Connecting...", 2, 2);
    display.endWrite();

    reporter.begin();

    display.startWrite();
    display.fillScreen(TFT_BLACK);
    display.drawString("Reporting as:", 2, 2);
    display.drawString(reporter.trackerId(), 2, 16);
    display.drawString("ESC to stop", 2, 40);
    display.endWrite();

    unsigned long lastReport = 0;
    char key;
    while (true) {
        if (pollKey(key) && key == Key::ESC) {
            return;
        }

        reporter.loop();

        unsigned long now = millis();
        if (now - lastReport >= REPORT_INTERVAL_MS) {
            lastReport = now;
            reporter.reportLocation(FIXED_LAT, FIXED_LON);
        }
        delay(5);
    }
}

static String mainMenuTitle()
{
    int32_t battery = M5.Power.getBatteryLevel(); // percent, or -1 if unavailable (e.g. no battery, USB only)
    return battery >= 0 ? "gps-tracker admin (" + String(battery) + "%)" : "gps-tracker admin";
}

static void mainMenuLoop()
{
    while (true) {
        bool gpsOn = ConfigStore::isGpsReportingEnabled();
        std::vector<String> options = {"Manage configs", "Scan for trackers",
                                        gpsOn ? "GPS reporting: ON" : "GPS reporting: OFF"};

        Menu menu(&display, mainMenuTitle(), options);
        int choice = menu.run();

        if (choice == 0) {
            manageConfigsFlow(); // includes "+ New config" -- see its doc
        } else if (choice == 1) {
            scanForTrackersFlow();
        } else if (choice == 2) {
            ConfigStore::setGpsReportingEnabled(!gpsOn);
            if (!gpsOn) {
                runGpsReporting();
            }
        }
        // choice == -1 (ESC on the main menu): just redraw.
    }
}

void setup()
{
    Serial.begin(115200);
    delay(1000);
    Serial.println("boot: starting setup()");

    Serial.println("boot: mounting LittleFS...");
    ConfigStore::begin();
    Serial.println("boot: LittleFS done");

    Serial.println("boot: init display (M5.begin())...");
    setupDisplay();
    Serial.println("boot: display done");

    Serial.println("boot: init keyboard...");
    setupKeyboard();
    Serial.println("boot: keyboard done");

    // Needs Wire already begin()'d -- setupKeyboard() just did that.
    Serial.println("boot: init LoRa antenna switch...");
    setupLoraAntenna();

    Serial.println("boot: init LoRa radio...");
    bool loraOk = loraRadio.begin(LORA_FREQUENCY_MHZ);
    Serial.printf("boot: LoRa radio init %s\n", loraOk ? "ok" : "FAILED -- scanning won't work");
    // Regulatory requirement for this frequency, not optional -- see
    // LORA_DUTY_CYCLE_PERCENT's doc in config.h.
    loraRadio.setDutyCycleLimit(LORA_DUTY_CYCLE_PERCENT);

    WiFi.mode(WIFI_STA); // needed for scanNetworks(), doesn't connect anywhere
    Serial.println("boot: setup() complete, entering menu");
}

void loop()
{
    mainMenuLoop(); // never returns; loop() is here only because Arduino requires it
}
