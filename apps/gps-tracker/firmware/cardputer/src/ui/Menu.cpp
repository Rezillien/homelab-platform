#include "Menu.h"

#include "../keyboard/Keyboard.h"

namespace {
constexpr int kRowHeight = 14;
constexpr int kTitleHeight = 16;
} // namespace

Menu::Menu(M5GFX *display, const String &title, const std::vector<String> &options)
    : display_(display), title_(title), options_(options), selected_(0), scrollOffset_(0)
{
}

void Menu::draw()
{
    const int visibleRows = (display_->height() - kTitleHeight) / kRowHeight;

    if (selected_ < scrollOffset_) {
        scrollOffset_ = selected_;
    } else if (selected_ >= scrollOffset_ + visibleRows) {
        scrollOffset_ = selected_ - visibleRows + 1;
    }

    display_->startWrite();
    display_->fillScreen(TFT_BLACK);
    display_->setTextColor(TFT_WHITE, TFT_BLACK);
    display_->drawString(title_, 2, 2);
    display_->drawFastHLine(0, kTitleHeight - 2, display_->width(), TFT_WHITE);

    for (int row = 0; row < visibleRows; row++) {
        int index = scrollOffset_ + row;
        if (index >= (int)options_.size())
            break;

        int y = kTitleHeight + row * kRowHeight;
        if (index == selected_) {
            display_->fillRect(0, y, display_->width(), kRowHeight, TFT_WHITE);
            display_->setTextColor(TFT_BLACK, TFT_WHITE);
        } else {
            display_->setTextColor(TFT_WHITE, TFT_BLACK);
        }
        display_->drawString(options_[index], 4, y + 1);
    }

    display_->endWrite();
}

int Menu::run(int initialSelected)
{
    selected_ = initialSelected;
    if (selected_ < 0 || selected_ >= (int)options_.size())
        selected_ = 0;
    scrollOffset_ = 0;

    setKeyMode(KeyMode::Navigation); // `~;,./ act as ESC/UP/LEFT/DOWN/RIGHT here, no Fn needed
    draw();

    char key;
    while (true) {
        if (pollKey(key)) {
            if (key == Key::UP) {
                selected_ = (selected_ - 1 + (int)options_.size()) % (int)options_.size();
                draw();
            } else if (key == Key::DOWN) {
                selected_ = (selected_ + 1) % (int)options_.size();
                draw();
            } else if (key == Key::SELECT) {
                return selected_;
            } else if (key == Key::ESC) {
                return -1;
            }
        }
        delay(5);
    }
}
