#include "Keyboard.h"

#include <Adafruit_TCA8418.h>
#include <Wire.h>

namespace {

constexpr uint8_t kRows = 7;
constexpr uint8_t kCols = 8;

// M5Unified/M5GFX never touch the standard Arduino Wire object -- they use
// their own internal I2C driver (M5.In_I2C) for board auto-detection, built
// directly on the ESP-IDF driver, not TwoWire. Adafruit_TCA8418::begin()
// defaults to &Wire, so without this it's talking to a bus nothing ever
// configured. These are the same pins the manual I2C scan confirmed the
// TCA8418 responds on.
constexpr int kI2cSda = 8;
constexpr int kI2cScl = 9;

constexpr uint8_t kFnRow = 2, kFnCol = 0;
constexpr uint8_t kShiftRow = 2, kShiftCol = 1;

Adafruit_TCA8418 tca;
bool keyboardFound = false;

bool fnHeld = false;
bool shiftHeld = false;
int8_t heldRow = -1, heldCol = -1;

KeyMode keyMode = KeyMode::Navigation;

String queue;

// Same physical 4x14 layout M5Stack's own Cardputer Adv reference demo
// (M5Cardputer-UserDemo, main/hal/keyboard/keyboard.cpp) uses, trimmed to
// {plain, shift, fn} -- we don't need its BLE/IR/emote Fn-actions, just
// enough Fn combos for menu navigation (arrows, esc).
const char keyMap[4][14][3] = {
    {{'`', '~', Key::ESC},
     {'1', '!', 0},
     {'2', '@', 0},
     {'3', '#', 0},
     {'4', '$', 0},
     {'5', '%', 0},
     {'6', '^', 0},
     {'7', '&', 0},
     {'8', '*', 0},
     {'9', '(', 0},
     {'0', ')', 0},
     {'-', '_', 0},
     {'=', '+', 0},
     {Key::BSP, Key::BSP, Key::BSP}},
    {{'\t', '\t', 0},
     {'q', 'Q', 0},
     {'w', 'W', 0},
     {'e', 'E', 0},
     {'r', 'R', 0},
     {'t', 'T', 0},
     {'y', 'Y', 0},
     {'u', 'U', 0},
     {'i', 'I', 0},
     {'o', 'O', 0},
     {'p', 'P', 0},
     {'[', '{', 0},
     {']', '}', 0},
     {'\\', '|', 0}},
    {{0, 0, 0},
     {0, 0, 0}, // fn, shift -- handled as modifiers below, not char-emitting
     {'a', 'A', 0},
     {'s', 'S', 0},
     {'d', 'D', 0},
     {'f', 'F', 0},
     {'g', 'G', 0},
     {'h', 'H', 0},
     {'j', 'J', 0},
     {'k', 'K', 0},
     {'l', 'L', 0},
     {';', ':', Key::UP},
     {'\'', '"', 0},
     {Key::SELECT, Key::SELECT, Key::SELECT}},
    {{0, 0, 0},
     {0, 0, 0}, // ctrl, opt -- unused by this app
     {0, 0, 0}, // alt -- unused by this app
     {'z', 'Z', 0},
     {'x', 'X', 0},
     {'c', 'C', 0},
     {'v', 'V', 0},
     {'b', 'B', 0},
     {'n', 'N', 0},
     {'m', 'M', 0},
     {',', '<', Key::LEFT},
     {'.', '>', Key::DOWN},
     {'/', '?', Key::RIGHT},
     {' ', ' ', ' '}},
};

void handleEvent(uint8_t eventRaw)
{
    bool pressed = eventRaw & 0x80;
    uint16_t buf = (eventRaw & 0x7F) - 1;
    uint8_t rawRow = buf / 10;
    uint8_t rawCol = buf % 10;

    if (rawRow >= kRows || rawCol >= kCols)
        return;

    // Same remap M5Cardputer-UserDemo applies to go from the TCA8418's raw
    // matrix row/col to this keyboard's logical 4x14 layout.
    uint8_t col = rawRow * 2 + (rawCol > 3 ? 1 : 0);
    uint8_t row = (rawCol + 4) % 4;

    if (row == kFnRow && col == kFnCol) {
        fnHeld = pressed;
        return;
    }
    if (row == kShiftRow && col == kShiftCol) {
        shiftHeld = pressed;
        return;
    }

    if (pressed) {
        heldRow = row;
        heldCol = col;
        return;
    }

    // Released: only emit if it's the same key we tracked as pressed.
    if (heldRow != row || heldCol != col) {
        heldRow = heldCol = -1;
        return;
    }

    // The 5 dual-purpose keys (`/~, ;, comma, period, slash) carry their
    // nav meaning in the table's fn slot. In Navigation mode that slot wins
    // outright -- no Fn needed, and shift doesn't matter (`~` and plain `
    // both mean ESC). Keys without a nav meaning (fn slot == 0) fall
    // through to the normal plain/shift/fn lookup either way.
    uint8_t layer;
    if (keyMode == KeyMode::Navigation && keyMap[row][col][2] != 0) {
        layer = 2;
    } else {
        layer = fnHeld ? 2 : (shiftHeld ? 1 : 0);
    }
    char c = keyMap[row][col][layer];
    if (c != 0) {
        queue += c;
    }

    heldRow = heldCol = -1;
}

} // namespace

void setKeyMode(KeyMode mode)
{
    keyMode = mode;
}

void setupKeyboard()
{
    Wire.begin(kI2cSda, kI2cScl);

    // Defaults to TCA8418_DEFAULT_ADDR (0x34) on the Wire object we just configured.
    keyboardFound = tca.begin();
    Serial.printf("Keyboard: Adafruit_TCA8418.begin() = %d\n", keyboardFound);
    if (!keyboardFound) {
        Serial.println("Keyboard: TCA8418 not found on I2C -- no keyboard input will work");
        return;
    }

    tca.matrix(kRows, kCols);
    tca.flush();
    tca.enableInterrupts();
}

bool pollKey(char &out)
{
    if (!keyboardFound) {
        return false;
    }

    while (tca.available()) {
        handleEvent(tca.getEvent());
    }

    if (queue.length() > 0) {
        out = queue.charAt(0);
        queue.remove(0, 1);
        return true;
    }
    return false;
}
