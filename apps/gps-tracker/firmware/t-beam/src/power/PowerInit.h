#pragma once

// The T-Beam Supreme's onboard LoRa radio, OLED screen, and GNSS module are
// each powered through a specific AXP2101 PMU rail, OFF at reset --
// RadioLib's SX1262 begin(), the OLED's I2C connect(), and the GPS UART can
// all look/behave fine talking to their own digital interface even with
// the rest of the peripheral unpowered, so this has to run before
// LoraRadio::begin(), setupStatusDisplay(), or setupGps() or any of them
// silently does nothing. Ported from Meshtastic's src/Power.cpp
// (axpChipInit(), the LILYGO_TBEAM_S3_CORE branch).
void setupPower();

// Battery percentage (0-100) from the AXP2101's fuel gauge, or -1 if the
// PMU wasn't found at setupPower() time or no battery is connected (e.g.
// running on USB only).
int getBatteryPercent();

// True the moment a short press of the physical PWR button is detected (it
// isn't a plain GPIO -- it's wired to the AXP2101's dedicated power-key
// input, see setupPower()'s XPOWERS_AXP2101_PKEY_SHORT_IRQ). Reading this
// clears the underlying IRQ flag, so it's edge-triggered: call it once per
// loop() iteration and act on a true return, don't poll it repeatedly
// expecting it to stay true. False if the PMU wasn't found.
bool wasSleepButtonPressed();
