#include "LoraAntenna.h"

#include <Arduino.h>
#include <Wire.h>

namespace {
constexpr uint8_t kPi4ioAddr = 0x43;
constexpr uint8_t kRegIoDir = 0x03;
constexpr uint8_t kRegOutSet = 0x05;
constexpr uint8_t kRegOutHighImpedance = 0x07;

bool writeReg(uint8_t reg, uint8_t value)
{
    Wire.beginTransmission(kPi4ioAddr);
    Wire.write(reg);
    Wire.write(value);
    return Wire.endTransmission() == 0;
}
} // namespace

void setupLoraAntenna()
{
    bool ok = writeReg(kRegIoDir, 0b00000001);
    ok = writeReg(kRegOutHighImpedance, 0b00000000) && ok;
    ok = writeReg(kRegOutSet, 0b00000001) && ok;

    Serial.printf("LoraAntenna: CAP LoRa antenna switch init %s\n", ok ? "ok" : "FAILED (0x43 not on I2C?)");
}
