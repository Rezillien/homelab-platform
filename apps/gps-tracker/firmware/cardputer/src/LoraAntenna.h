#pragma once

// The CAP LoRa 1262 is a detachable module with its own antenna switch
// (a PI4IOE5V6408 I2C IO expander) that must be configured before the LoRa
// radio actually transmits/receives -- otherwise RadioLib will happily
// report success while nothing goes over the air. Ported from Meshtastic's
// firmware/src/platform/extra_variants/m5stack_cardputer_adv/variant.cpp.
// Call once, after Wire is already begin()'d (setupKeyboard() does this).
void setupLoraAntenna();
