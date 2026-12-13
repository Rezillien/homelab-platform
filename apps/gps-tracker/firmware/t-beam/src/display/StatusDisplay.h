#pragma once

#include <Arduino.h>

// Onboard 1.3" SH1106 OLED (I2C, variant.h: I2C_SDA=17/I2C_SCL=18) status
// screen -- so boot/reboot/connectivity state is visible without a serial
// monitor open.
void setupStatusDisplay();

struct StatusInfo {
    String trackerId;
    String team; // ConfigStore's RuntimeConfig::team -- empty if never configured
    bool wifiConnected = false;
    String wifiIp;
    bool mqttConnected = false;
    bool loraOk = false;
    bool haveLastPoll = false;
    unsigned long lastPollAgoMs = 0;
    int batteryPercent = -1; // -1 = no battery connected / PMU unavailable
    bool gpsHasFix = false;
    double gpsLat = 0;
    double gpsLon = 0;
    uint32_t gpsSatellites = 0; // meaningful even before gpsHasFix -- "0 satellites" vs "6, no fix yet" are different states

    // NetworkTask's most recent config-apply outcome (see
    // getConfigApplyStatus() in NetworkTask.h) -- main.cpp copies this in
    // fresh on every render, it doesn't own any of this state itself.
    // configApplyResultAgoMs is only meaningful when haveConfigApplyResult
    // is true; renderStatusDisplay() below shows the outcome screen only
    // while it's recent (see kConfigResultDisplayMs in StatusDisplay.cpp),
    // then falls back to the normal frame on its own -- no separate call
    // needed to "dismiss" it.
    bool haveConfigApplyResult = false;
    bool configApplyConnected = false;
    unsigned long configApplyResultAgoMs = 0;
};

// Call whenever something worth showing changes (or just periodically --
// the uptime line updates every call regardless). Shows the outcome of a
// recent config-push apply (see StatusInfo::haveConfigApplyResult) instead
// of the normal frame while that result is still fresh.
void renderStatusDisplay(const StatusInfo &info);

// Shown right after a LoRa config push addressed to us is received (see
// LoraScanner::listenAndHandle()'s kConfigReceived), before the resulting
// WiFi connect attempt -- which can take a few seconds -- so the screen
// doesn't look frozen on the last normal status frame while that happens.
// The result itself doesn't need its own render call: it arrives via
// StatusInfo above and renderStatusDisplay() picks it up on its own.
void renderConfigReceived(const String &newTrackerId, const String &newSsid);

// Shown right before entering light sleep (see SleepControl.h) -- stays on
// screen for the whole sleep (the OLED itself isn't put to sleep or
// powered down here, just left showing this).
void renderSleeping();
