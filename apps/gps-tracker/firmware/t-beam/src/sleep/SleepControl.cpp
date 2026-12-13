#include "SleepControl.h"

#include <Arduino.h>
#include <WiFi.h>
#include <driver/gpio.h>
#include <esp_sleep.h>

#include "PowerInit.h"
#include "StatusDisplay.h"

namespace {
// T-Beam Supreme's AXP2101 PMU_IRQ line (Meshtastic's variant.h) -- active
// low, pulled low by the PMU while any of its enabled IRQ flags is
// pending. setupPower() only enables PKEY_SHORT_IRQ, so in practice the
// only thing that can wake us here is a short PWR button press.
constexpr gpio_num_t kPmuIrqPin = GPIO_NUM_40;
} // namespace

void enterLightSleep()
{
    Serial.println("SleepControl: entering light sleep, press PWR to wake");
    renderSleeping();

    // Espressif's own docs: WiFi (and BT) must be disabled before light
    // sleep. Left off on wake -- TrackerReporter::loop() already
    // reconnects whenever WiFi.status() != WL_CONNECTED.
    WiFi.disconnect(true);
    WiFi.mode(WIFI_OFF);

    gpio_wakeup_enable(kPmuIrqPin, GPIO_INTR_LOW_LEVEL);
    esp_sleep_enable_gpio_wakeup();

    Serial.flush();
    esp_light_sleep_start();

    gpio_wakeup_disable(kPmuIrqPin);

    // The very button press that just woke us also set the AXP2101's
    // PKEY_SHORT IRQ flag -- consume/clear it here (wasSleepButtonPressed()
    // clears as a side effect of reading) so the next loop() iteration
    // doesn't see it as a *new* press and immediately sleep again.
    wasSleepButtonPressed();

    Serial.println("SleepControl: woke up");
}
