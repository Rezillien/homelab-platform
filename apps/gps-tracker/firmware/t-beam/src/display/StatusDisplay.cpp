#include "StatusDisplay.h"

#include <Preferences.h>
#include <SH1106Wire.h>
#include <Wire.h>

namespace {
// 0x3C is NOT the OLED -- it's the QMC6310N magnetometer sharing this bus.
// Confirmed against real Meshtastic firmware's own boot log on this exact
// board: "QMC6310N found at address 0x3C" / "SH1106 found at address 0x3d".
// We had these backwards, which is the actual root cause of the blank
// screen -- every display command was going to the magnetometer, which
// just silently accepts/ignores them, while init()/connect() reported
// success throughout since neither checks who's really on the other end.
constexpr uint8_t kOledAddr = 0x3d;
constexpr int kOledSda = 17;
constexpr int kOledScl = 18;

// sda/scl = -1, -1: matches how Meshtastic's Screen.cpp constructs this
// exact display on this exact board (dispdev = new SH1106Wire(address, -1,
// -1, geometry, ...)) -- -1 tells connect() "someone else already called
// Wire.begin(), don't touch the pins". We call Wire.begin() ourselves in
// setupStatusDisplay() below. Previously we passed 17/18 directly into the
// constructor, which made connect() call Wire.begin() a *second* time on
// top of our own -- re-begin()ing the same I2C peripheral on ESP32 Arduino
// can leave it misconfigured even though a presence scan still ACKs fine.
SH1106Wire display(kOledAddr, -1, -1);
uint32_t bootCount = 0;

// How long a fresh config-apply result stays on screen before
// renderStatusDisplay() falls back to the normal status frame -- long
// enough to actually read, short enough that the display doesn't get stuck
// showing a stale one-off screen once the network task moves on.
constexpr unsigned long kConfigResultDisplayMs = 4000;

// connect() always returns true -- it just calls Wire.begin(), with no I2C
// ACK check -- so display.init() succeeding tells us nothing about whether
// the OLED is actually present or at the address we guessed. Do a real
// scan so a wrong address (0x3C vs 0x3D) or dead bus shows up in the log
// instead of just a blank screen.
void scanI2cBus()
{
    Serial.print("StatusDisplay: I2C scan on SDA=17/SCL=18:");
    bool any = false;
    for (uint8_t addr = 0x08; addr <= 0x77; addr++) {
        Wire.beginTransmission(addr);
        if (Wire.endTransmission() == 0) {
            Serial.printf(" 0x%02x", addr);
            any = true;
        }
    }
    if (!any) {
        Serial.print(" (nothing responded)");
    }
    Serial.println();
}
} // namespace

void setupStatusDisplay()
{
    // Once, here -- not again inside display.init()/connect(). See the
    // display's constructor comment above.
    Wire.begin(kOledSda, kOledScl);

    scanI2cBus();

    bool ok = display.init();
    Serial.printf("StatusDisplay: display.init() = %d (this returns true even if nothing is on the bus -- see the "
                   "scan above for the real signal)\n",
                   ok);

    display.flipScreenVertically();
    display.setFont(ArialMT_Plain_10);
    display.setTextAlignment(TEXT_ALIGN_LEFT);

    // Persisted across reboots -- the live uptime resets to 0 on every
    // reset, but this keeps incrementing, so a quick reboot you might miss
    // watching the screen still shows up as "Boot #N" changing.
    Preferences prefs;
    prefs.begin("tbeam", false);
    bootCount = prefs.getUInt("bootCount", 0) + 1;
    prefs.putUInt("bootCount", bootCount);
    prefs.end();

    display.clear();
    display.drawString(0, 0, "Booting...");
    display.drawString(0, 16, "Boot #" + String(bootCount));
    display.display();
}

void renderStatusDisplay(const StatusInfo &info)
{
    display.clear();

    if (info.haveConfigApplyResult && info.configApplyResultAgoMs < kConfigResultDisplayMs) {
        display.drawString(0, 0, "Config applied!");
        display.drawString(0, 16, info.configApplyConnected ? "WiFi connected!" : "WiFi connect FAILED");
        display.drawString(0, 28, info.configApplyConnected ? "IP: " + info.wifiIp : "Check credentials");
        display.drawString(0, 44, "ID: " + info.trackerId);
        display.display();
        return;
    }

    // 10px pitch (was 12, with only 5 rows) to fit a 6th row for GPS status
    // in the SH1106's 64px height -- untested how tight this looks on real
    // hardware (no line-gap left at 10px for a 10pt font), flag if it looks
    // cramped.
    display.drawString(0, 0, "Boot #" + String(bootCount) + "  Up:" + String(millis() / 1000) + "s");

    String idLine = "ID: " + (info.trackerId.length() ? info.trackerId : String("..."));
    idLine += info.batteryPercent >= 0 ? "  Bat:" + String(info.batteryPercent) + "%" : "  Bat:--";
    display.drawString(0, 10, idLine);

    // WiFi and MQTT share one row (was two) to make room for the team row
    // below without adding a 7th row -- this display has no room left at
    // the current 10px pitch (see this function's comment above). Drops
    // the WiFi IP that used to show here; connected/not is what actually
    // matters for a glance-at-a-tracker check, not its address.
    display.drawString(0, 20, String("WiFi:") + (info.wifiConnected ? "OK" : "--") + "  MQTT:" + (info.mqttConnected ? "OK" : "--"));
    display.drawString(0, 30, "Team: " + (info.team.length() ? info.team : String("(none)")));

    String loraLine = String("LoRa: ") + (info.loraOk ? "ready" : "FAILED");
    if (info.haveLastPoll) {
        loraLine += "  poll " + String(info.lastPollAgoMs / 1000) + "s ago";
    }
    display.drawString(0, 40, loraLine);

    String gpsLine = "GPS: ";
    if (info.gpsHasFix) {
        gpsLine += String(info.gpsLat, 4) + "," + String(info.gpsLon, 4);
    } else {
        gpsLine += "searching (" + String(info.gpsSatellites) + "sat)";
    }
    display.drawString(0, 50, gpsLine);

    display.display();
}

void renderConfigReceived(const String &newTrackerId, const String &newSsid)
{
    display.clear();
    display.drawString(0, 0, "Config received!");
    display.drawString(0, 16, "New ID: " + newTrackerId);
    display.drawString(0, 28, "SSID: " + newSsid);
    display.drawString(0, 44, "Connecting...");
    display.display();
}

void renderSleeping()
{
    display.clear();
    display.drawString(0, 0, "Sleeping...");
    display.drawString(0, 16, "Press PWR to wake");
    display.display();
}
