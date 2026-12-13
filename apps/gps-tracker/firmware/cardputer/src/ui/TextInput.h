#pragma once

#include <M5Unified.h>

// A single-line text field with a cursor: printable keys insert, BSP
// deletes, SELECT confirms, ESC cancels. `masked` draws entered characters
// as '*' (for passwords) while still returning the real text.
class TextInput {
  public:
    TextInput(M5GFX *display, const String &title, const String &initialText = "", bool masked = false);

    // Blocks, polling the keyboard. Returns true with `outText` filled on
    // SELECT, false (outText untouched) if cancelled with ESC.
    bool run(String &outText);

  private:
    void draw();

    M5GFX *display_;
    String title_;
    String text_;
    bool masked_;
};
