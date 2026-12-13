#include "TextInput.h"

#include "../keyboard/Keyboard.h"

TextInput::TextInput(M5GFX *display, const String &title, const String &initialText, bool masked)
    : display_(display), title_(title), text_(initialText), masked_(masked)
{
}

void TextInput::draw()
{
    display_->startWrite();
    display_->fillScreen(TFT_BLACK);
    display_->setTextColor(TFT_WHITE, TFT_BLACK);
    display_->drawString(title_, 2, 2);
    display_->drawFastHLine(0, 16, display_->width(), TFT_WHITE);

    String shown;
    if (masked_) {
        for (unsigned int i = 0; i < text_.length(); i++)
            shown += '*';
    } else {
        shown = text_;
    }
    shown += "_"; // cursor, always at the end (append-only editing)

    display_->drawString(shown, 2, 24);
    display_->endWrite();
}

bool TextInput::run(String &outText)
{
    // While typing, `~;,./ are literal characters (passwords/IDs can
    // legitimately contain them) -- only Menu screens treat them as
    // navigation. Fn+backtick still works as ESC either way.
    setKeyMode(KeyMode::Text);
    draw();

    char key;
    while (true) {
        if (pollKey(key)) {
            bool changed = false;

            if (key == Key::SELECT) {
                setKeyMode(KeyMode::Navigation);
                outText = text_;
                return true;
            } else if (key == Key::ESC) {
                setKeyMode(KeyMode::Navigation);
                return false;
            } else if (key == Key::BSP) {
                if (text_.length() > 0) {
                    text_.remove(text_.length() - 1);
                    changed = true;
                }
            } else if (key >= 0x20 && key < 0x7f) {
                text_ += key;
                changed = true;
            }

            if (changed)
                draw();
        }
        delay(5);
    }
}
