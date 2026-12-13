#pragma once

#include <M5Unified.h>

// M5Unified's own display object (an M5GFX, LovyanGFX-family API), bound to
// whatever panel/pins M5.begin() auto-detected for this board.
extern M5GFX &display;

// Calls M5.begin(), which auto-detects this exact board (display panel +
// pins, backlight, I2C bus pins for Wire) instead of us hand-configuring
// them -- same SDK M5Stack's own Cardputer Adv reference demo uses.
void setupDisplay();
