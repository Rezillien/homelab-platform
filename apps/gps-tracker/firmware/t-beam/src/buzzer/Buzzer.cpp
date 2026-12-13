#include "Buzzer.h"

#include <Arduino.h>

namespace {
// Disabled for now -- both playBootBeep() and playBuzz() no-op below
// instead of driving the piezo. Flip back to true to re-enable; nothing
// else (the MQTT trigger-buzz subscription, the server endpoint) needs to
// change to bring the buzzer back.
constexpr bool kBuzzerEnabled = false;

constexpr int kBuzzerPin = 21;
// Measured resonant/loudest frequency for this buzzer (found via the
// earlier frequency-sweep test).
constexpr unsigned int kNotificationFrequencyHz = 2700;
constexpr unsigned long kBeepOnMs = 500;
constexpr unsigned long kBeepGapMs = 500;
constexpr int kBeepCount = 120;

constexpr unsigned long kBuzzOnMs = 120;
constexpr unsigned long kBuzzGapMs = 90;
constexpr int kBuzzCount = 3;
} // namespace

void playBootBeep()
{
    if (!kBuzzerEnabled) return;

    for (int i = 0; i < kBeepCount; i++) {
        unsigned int freq = kNotificationFrequencyHz + i * 100;
        Serial.print("Buzzer freq: ");
        Serial.println(freq);

        tone(kBuzzerPin, freq);
        delay(kBeepOnMs);
        noTone(kBuzzerPin);
        if (i < kBeepCount - 1) {
            delay(kBeepGapMs);
        }
    }
}

void playBuzz()
{
    if (!kBuzzerEnabled) return;

    for (int i = 0; i < kBuzzCount; i++) {
        tone(kBuzzerPin, kNotificationFrequencyHz);
        delay(kBuzzOnMs);
        noTone(kBuzzerPin);
        if (i < kBuzzCount - 1) {
            delay(kBuzzGapMs);
        }
    }
}
