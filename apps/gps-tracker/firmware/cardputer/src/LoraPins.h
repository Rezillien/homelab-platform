// M5Stack Cardputer Adv's CAP LoRa 1262 module (SX1262) pins, lifted from
// Meshtastic's firmware/variants/esp32s3/m5stack_cardputer_adv/variant.h.
#pragma once

#include <LoraRadio.h>

inline LoraPins loraPins()
{
    return LoraPins{
        .cs = 5,
        .irq = 4,  // DIO1
        .rst = 3,
        .busy = 6, // DIO2
        .sck = 40,
        .miso = 39,
        .mosi = 14,
    };
}
