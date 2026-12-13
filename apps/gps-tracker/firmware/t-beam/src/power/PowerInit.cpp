#include "PowerInit.h"

#include <Arduino.h>
#include <Wire.h>
#include <XPowersLib.h>

namespace {
// T-Beam Supreme's PMU is on Wire1, not the default Wire -- variant.h:
// I2C_SDA1=42, I2C_SCL1=41 ("Used for PMU management and PCF8563").
constexpr int kPmuSda = 42;
constexpr int kPmuScl = 41;

// Kept around (not just a local in setupPower()) so getBatteryPercent()
// can reuse the same, already-initialized PMU instance.
XPowersLibInterface *pmu = nullptr;
} // namespace

void setupPower()
{
    Wire1.begin(kPmuSda, kPmuScl);

    // setPowerChannelVoltage()/enablePowerOutput() are protected on the
    // concrete XPowersAXP2101 but public on the abstract interface it
    // implements -- Meshtastic's own Power.cpp works around this the same
    // way, going through an XPowersLibInterface* rather than the concrete
    // type directly.
    pmu = new XPowersAXP2101(Wire1, kPmuSda, kPmuScl);
    if (!pmu->init()) {
        Serial.println("PowerInit: AXP2101 PMU not found -- LoRa radio and OLED may have no power");
        delete pmu;
        pmu = nullptr;
        return;
    }

    Serial.printf("PowerInit: AXP2101 found, chip ID 0x%02x\n", pmu->getChipID());

    // Full LILYGO_TBEAM_S3_CORE rail set from Meshtastic's Power.cpp,
    // confirmed against its actual boot log on this exact board (every
    // channel below reads "+ Voltage:3300 mV" there) -- not just the LoRa
    // (ALDO3) and OLED (ALDO1) rails we cared about, in case anything else
    // depends on one of these being on too.
    pmu->setPowerChannelVoltage(XPOWERS_ALDO4, 3300); // gnss module
    pmu->enablePowerOutput(XPOWERS_ALDO4);

    pmu->setPowerChannelVoltage(XPOWERS_ALDO3, 3300); // lora radio
    pmu->enablePowerOutput(XPOWERS_ALDO3);

    pmu->setPowerChannelVoltage(XPOWERS_DCDC3, 3300); // m.2 interface
    pmu->enablePowerOutput(XPOWERS_DCDC3);

    pmu->setPowerChannelVoltage(XPOWERS_ALDO2, 3300); // required for sensor/screen I2C per Meshtastic's own comment
    pmu->enablePowerOutput(XPOWERS_ALDO2);

    pmu->setPowerChannelVoltage(XPOWERS_ALDO1, 3300); // 6-axis, magnetometer, bme280, oled screen
    pmu->enablePowerOutput(XPOWERS_ALDO1);

    pmu->setPowerChannelVoltage(XPOWERS_BLDO1, 3300); // sdcard
    pmu->enablePowerOutput(XPOWERS_BLDO1);

    pmu->disablePowerOutput(XPOWERS_DCDC2);
    pmu->disablePowerOutput(XPOWERS_DCDC5);
    pmu->disablePowerOutput(XPOWERS_DLDO1);
    pmu->disablePowerOutput(XPOWERS_DLDO2);
    pmu->disablePowerOutput(XPOWERS_VBACKUP);

    // LILYGO's own hw docs warn that touching an LDO-powered I2C device
    // before its rail has actually settled causes the bus to "fail or
    // freeze" -- enablePowerOutput() returns as soon as the *command* is
    // sent, not once the rail is stable. We were calling
    // setupStatusDisplay() (I2C scan + display.init()) immediately after
    // this returned, with zero settling time.
    delay(200);

    // Read the PMU's own state back rather than trusting the call
    // succeeded just because it didn't return an obvious error -- this is
    // the actual ground truth for whether the rails are on.
    Serial.printf("PowerInit: readback -- ALDO3 available=%d enabled=%d voltage=%umV\n", pmu->isChannelAvailable(XPOWERS_ALDO3),
                  pmu->isPowerChannelEnable(XPOWERS_ALDO3), pmu->getPowerChannelVoltage(XPOWERS_ALDO3));
    Serial.printf("PowerInit: readback -- ALDO1 available=%d enabled=%d voltage=%umV\n", pmu->isChannelAvailable(XPOWERS_ALDO1),
                  pmu->isPowerChannelEnable(XPOWERS_ALDO1), pmu->getPowerChannelVoltage(XPOWERS_ALDO1));

    // The physical PWR button is wired to this PMU's dedicated power-key
    // (PEK) input, not a plain GPIO -- the AXP2101 itself distinguishes a
    // short vs. long press and reports it as an IRQ flag over I2C. Disable
    // every other IRQ source first (battery/VBUS/etc. -- we don't act on
    // any of them) so only a short press can ever set the flag
    // wasSleepButtonPressed() checks.
    pmu->disableIRQ(XPOWERS_AXP2101_ALL_IRQ);
    pmu->clearIrqStatus();
    pmu->enableIRQ(XPOWERS_AXP2101_PKEY_SHORT_IRQ);
}

int getBatteryPercent()
{
    if (!pmu || !pmu->isBatteryConnect()) {
        return -1;
    }
    return pmu->getBatteryPercent();
}

bool wasSleepButtonPressed()
{
    if (!pmu) {
        return false;
    }
    // We no longer trust the PMU_IRQ GPIO's edge directly (the same
    // reasoning as Meshtastic's own Power::runOnce(): it can fire
    // spuriously) -- getIrqStatus() re-reads the flags over I2C, which is
    // the actual ground truth.
    pmu->getIrqStatus();
    bool pressed = pmu->isPekeyShortPressIrq();
    pmu->clearIrqStatus();
    return pressed;
}
