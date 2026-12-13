#include "Display.h"

M5GFX &display = M5.Display;

void setupDisplay()
{
    auto cfg = M5.config();
    M5.begin(cfg);

    // M5Cardputer-UserDemo (M5Stack's own Cardputer Adv reference demo)
    // doesn't call setRotation() either -- M5Unified's board auto-detection
    // already picks the correct default orientation for this exact board.
    display.setBrightness(128);
    display.setTextColor(TFT_WHITE, TFT_BLACK);
    display.setFont(&fonts::Font0);
    display.setTextSize(1);
    display.fillScreen(TFT_BLACK);

    // board_M5CardputerADV = 24, board_M5Cardputer = 14 (lgfx/boards.hpp) --
    // if this ever prints 14 (or anything else), the ADV-specific I2C probe
    // in M5GFX's autodetect didn't see what it expected and fell back.
    Serial.printf("Display: %dx%d, board=%d (24=CardputerADV, 14=Cardputer)\n", display.width(), display.height(),
                  (int)M5.getBoard());
}
