#include "GpsReader.h"

#include <TinyGPSPlus.h>
#include <freertos/FreeRTOS.h>
#include <freertos/semphr.h>

namespace {
constexpr int kGpsRxPin = 9; // ESP32 RX <- GPS TX (variant.h: GPS_RX_PIN)
constexpr int kGpsTxPin = 8; // ESP32 TX -> GPS RX (variant.h: GPS_TX_PIN)
constexpr uint32_t kGpsBaud = 9600;
constexpr unsigned long kFixStaleMs = 5000;

TinyGPSPlus gps;

// Guards latestFix below -- see publishGpsFix()/getGpsFix() in GpsReader.h.
SemaphoreHandle_t fixMutex = xSemaphoreCreateMutex();
GpsFix latestFix;
} // namespace

void setupGps()
{
    // Bigger than HardwareSerial's default 256-byte RX buffer: loop() can
    // block for up to ~2s at a time in LoraScanner::listenAndHandle() (see
    // t-beam/README.md), during which nothing drains this UART. At 9600
    // baud a single 1Hz burst of NMEA sentences (GGA+RMC+GSV+...) can run
    // several hundred bytes, so the default buffer risks silently dropping
    // bytes -- and therefore whole sentences -- across a long LoRa listen.
    // Must be called before begin().
    Serial1.setRxBufferSize(2048);
    Serial1.begin(kGpsBaud, SERIAL_8N1, kGpsRxPin, kGpsTxPin);
}

void pumpGps()
{
    while (Serial1.available()) {
        gps.encode(Serial1.read());
    }
}

bool hasGpsFix()
{
    return gps.location.isValid() && gps.location.age() < kFixStaleMs;
}

double gpsLatitude()
{
    return gps.location.lat();
}

double gpsLongitude()
{
    return gps.location.lng();
}

uint32_t gpsSatellites()
{
    return gps.satellites.isValid() ? gps.satellites.value() : 0;
}

void publishGpsFix()
{
    GpsFix fix;
    fix.hasFix = hasGpsFix();
    fix.lat = gpsLatitude();
    fix.lon = gpsLongitude();
    fix.satellites = gpsSatellites();

    xSemaphoreTake(fixMutex, portMAX_DELAY);
    latestFix = fix;
    xSemaphoreGive(fixMutex);
}

GpsFix getGpsFix()
{
    xSemaphoreTake(fixMutex, portMAX_DELAY);
    GpsFix fix = latestFix;
    xSemaphoreGive(fixMutex);
    return fix;
}
