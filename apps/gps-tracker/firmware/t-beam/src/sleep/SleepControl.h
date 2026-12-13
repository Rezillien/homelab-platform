#pragma once

// Puts the ESP32-S3 into light sleep (CPU + most peripherals paused, RAM
// and peripheral driver state preserved) until the physical PWR button --
// wired to the AXP2101 PMU's dedicated power-key input, not a plain GPIO,
// see PowerInit.h's wasSleepButtonPressed() -- is pressed again. Blocks
// until that happens.
//
// Deliberately light sleep, not deep sleep: ESP32-S3's deep-sleep GPIO
// wake sources (ext0/ext1) are restricted to RTC-capable pins (GPIO 0-21),
// and the PMU's shared IRQ line (`PMU_IRQ` in Meshtastic's variant.h) is
// GPIO40 -- outside that range, so deep sleep could never be woken by this
// button at all. Light sleep's gpio_wakeup_enable() isn't restricted to
// the RTC-IO subset, which is also why Meshtastic uses light sleep (not
// deep sleep) for its own regular power-saving cycle on this board family;
// deep sleep there is reserved for a full AXP2101 PMU->shutdown(), a
// harder power-off that can only be recovered with a cold boot, not a
// resume.
//
// WiFi is disabled before sleeping (required -- Espressif's own docs say
// WiFi/BT must be off before light sleep) and simply left off on wake;
// TrackerReporter::loop()'s existing reconnect logic already handles "WiFi
// isn't connected" so nothing extra is needed here to bring it back.
// LoRa and GPS are untouched: not put to sleep, and not guaranteed to
// behave correctly *during* the sleep window (e.g. GPS bytes arriving
// while asleep are lost -- the same class of loss already accepted for a
// long blocking LoRa listen, see t-beam/README.md's "GPS" section), but
// both resume normally once awake.
void enterLightSleep();
