#pragma once

#include "LoraScanner.h" // for TrackerConfigPush
#include "TrackerReporter.h"

// Spawns the FreeRTOS task that owns all WiFi/MQTT/location-publish work
// (TrackerReporter::begin()/loop()/reportLocation()) exclusively, pinned to
// core 0 -- the WiFi/BT stack's own internal tasks already run there, so
// this keeps all networking-related work off core 1, which main.cpp's
// loop() (LoRa listening, GPS, display) has pinned to it by default
// (Arduino's own loopTask is core 1 unless configured otherwise). That's
// what actually fixes the "small window to receive LoRa packets" problem:
// core 1 is never blocked waiting on a WiFi/MQTT retry, so
// LoraScanner::listenAndHandle() runs back-to-back instead of once every
// up-to-~30s.
//
// From the moment this is called, `reporter` must only ever be touched
// from inside this task -- main.cpp/loop() goes through applyConfigPush()
// below instead of calling reporter.applyConfig()/tryConnectWifi()
// directly, and reads reporter.trackerId()/isMqttConnected() (both
// internally synchronized, safe from any task -- see TrackerReporter.h).
// Call once from setup(); reporter must outlive the task (it does -- it's
// a file-static global in main.cpp).
void startNetworkTask(TrackerReporter &reporter);

// Writes a freshly-decoded LoRa config push straight to configManagement's
// ConfigStore and returns immediately -- no round trip to the network
// task, no blocking wait. The network task re-snapshots ConfigStore every
// iteration of its own loop (see NetworkTask.cpp's networkTaskBody()) and
// picks up the change on its very next tick, aborting any in-progress
// reconnect attempt under stale credentials rather than running it to
// completion first (see TrackerReporter::loop()'s shouldAbort parameter) --
// so a config push is noticed well under a second after arriving, even if
// it lands mid-reconnect, and main.cpp's loop() never blocks waiting for a
// result. See getConfigApplyStatus() below for how the result eventually
// reaches the status display.
//
// Only ever expected to be called from the LoRa task, right after
// listenAndHandle() reports kConfigReceived.
void applyConfigPush(const TrackerConfigPush &config);

// What the network task most recently did in response to a config change --
// written by the network task (core 0) after each config-triggered connect
// attempt, read by main.cpp's render loop (core 1) to show the outcome.
// Both sides go through getConfigApplyStatus() below, which copies this
// under a mutex, so it's safe from either task.
struct ConfigApplyStatus {
    bool pending = false;         // a config-triggered (re)connect attempt is in progress right now
    bool haveResult = false;      // at least one config-triggered attempt has finished since boot
    bool connected = false;       // that attempt's WiFi outcome -- only meaningful if haveResult
    unsigned long resultAtMs = 0; // millis() when that attempt finished -- only meaningful if haveResult
};

// Thread-safe snapshot of the network task's most recent config-apply
// activity. Cheap (a mutex + small struct copy) -- call as often as needed
// from any task.
ConfigApplyStatus getConfigApplyStatus();
