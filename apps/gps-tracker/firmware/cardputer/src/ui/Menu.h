#pragma once

#include <M5Unified.h>
#include <vector>

// A scrollable list-of-strings picker: bordered title bar, highlighted
// selected row, scrolls if there are more options than fit.
class Menu {
  public:
    Menu(M5GFX *display, const String &title, const std::vector<String> &options);

    // Blocks, polling the keyboard, until SELECT or ESC is pressed.
    // Returns the selected index, or -1 if cancelled with ESC.
    int run(int initialSelected = 0);

  private:
    void draw();

    M5GFX *display_;
    String title_;
    const std::vector<String> &options_;
    int selected_;
    int scrollOffset_;
};
