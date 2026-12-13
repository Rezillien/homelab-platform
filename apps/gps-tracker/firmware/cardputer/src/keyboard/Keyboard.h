#pragma once

#include <Arduino.h>

// Special key codes returned alongside printable ASCII by pollKey(), matched
// to a matching physical key/Fn-combo:
//   BSP    -> del key
//   SELECT -> enter key
//   ESC    -> Fn + `
//   arrows -> Fn + , / ; / . / /   (left/up/down/right)
namespace Key {
constexpr char BSP = 0x08;
constexpr char SELECT = 0x0d;
constexpr char ESC = 0x1b;
constexpr char LEFT = (char)0xb4;
constexpr char UP = (char)0xb5;
constexpr char DOWN = (char)0xb6;
constexpr char RIGHT = (char)0xb7;
} // namespace Key

// Navigation: `, ; . / and ~ act as ESC/UP/LEFT/DOWN/RIGHT on a plain press
// (no Fn needed) -- for menu screens with no free text entry. Text: those
// same keys are literal characters, for typing into fields (passwords,
// tracker IDs, etc. can legitimately contain them). Defaults to Navigation.
enum class KeyMode { Navigation, Text };
void setKeyMode(KeyMode mode);

// Brings up the TCA8418 keypad matrix controller: Adafruit_TCA8418 on the
// default I2C bus, same driver + bus M5Stack's own Cardputer Adv reference
// demo (M5Cardputer-UserDemo) uses. Relies on M5.begin() having already
// configured Wire's pins for this board -- call setupDisplay() first.
void setupKeyboard();

// Polls the TCA8418 and drains one queued key event if available. Returns
// true and fills `out` when a key was read; call every loop().
bool pollKey(char &out);
