#pragma once

#include <Arduino.h>

// Onboard u-blox GNSS module (UART, variant.h: GPS_RX_PIN=9/GPS_TX_PIN=8,
// GPS_BAUDRATE=9600 -- see gps-tracker/firmware's tbeam-s3-core variant.h
// and configuration.h) via TinyGPSPlus's NMEA parser. Its power rail
// (AXP2101 ALDO4) has to be on before it'll transmit anything -- see
// setupPower() in PowerInit.cpp, which enables it -- but no I2C/SPI
// handshake to time here the way the LoRa radio and OLED needed; UART
// bytes either show up or they don't.
void setupGps();

// Feeds any bytes currently sitting in the UART buffer into the NMEA
// parser. Cheap and non-blocking (bounded by whatever's already buffered),
// call every loop() iteration so a long blocking call elsewhere (e.g.
// LoraScanner::listenAndHandle()) doesn't leave bytes piling up
// indefinitely -- see setupGps()'s larger-than-default RX buffer for the
// margin that buys during those blocking stretches.
void pumpGps();

// True once TinyGPSPlus has a location fix that isn't stale (no update in
// the last 5s -- a real, if arbitrary, cutoff: much shorter and normal 1Hz
// GPS update jitter could cause false negatives, much longer and a fix
// that's actually gone stale would still get reported as good).
bool hasGpsFix();

double gpsLatitude();
double gpsLongitude();

// 0 if the module hasn't reported a valid satellite count yet.
uint32_t gpsSatellites();

// Snapshot of the fix as of the most recent publishGpsFix() call -- see
// that function's doc for why this exists alongside hasGpsFix()/
// gpsLatitude()/gpsLongitude() above rather than replacing them.
struct GpsFix {
    double lat = 0;
    double lon = 0;
    bool hasFix = false;
    uint32_t satellites = 0;
};

// Copies hasGpsFix()/gpsLatitude()/gpsLongitude()/gpsSatellites()'s current
// values into a mutex-protected snapshot that getGpsFix() can read safely
// from a different task. Call once per loop() iteration, right after
// pumpGps() -- cheap (a lock + small struct copy), not itself a UART read.
// This exists because a second task (t-beam's network task, see
// NetworkTask.h) needs the current fix to decide what to publish, and
// reading TinyGPSPlus's internals directly from that task would race with
// pumpGps() feeding it new bytes on this one -- gpsLatitude() etc. above
// remain fine to call from whichever task calls pumpGps() itself (the
// status display does, and stays exactly as before).
void publishGpsFix();

// Thread-safe read of whatever publishGpsFix() last copied.
GpsFix getGpsFix();
