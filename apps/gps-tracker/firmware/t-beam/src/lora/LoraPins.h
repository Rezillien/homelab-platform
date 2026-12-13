// LILYGO T-Beam Supreme (ESP32-S3) onboard SX1262 pins, lifted from
// Meshtastic's firmware/variants/esp32s3/tbeam-s3-core/variant.h.
#pragma once

#include "LoraRadio.h"

inline LoraPins loraPins()
{
    return LoraPins{
        .cs = 10,
        .irq = 1,  // DIO1
        .rst = 5,
        .busy = 4, // DIO2
        .sck = 12,
        .miso = 13,
        .mosi = 11,
    };
}
