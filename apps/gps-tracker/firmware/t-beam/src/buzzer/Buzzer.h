#pragma once

// Onboard passive piezo buzzer, wired to GPIO 21 (a plain, otherwise-unused
// GPIO on the T-Beam Supreme -- not on a PMU rail like the LoRa radio/OLED/
// GPS are, so no setupPower() dependency). A passive buzzer needs a driven
// square wave to make sound (unlike an active buzzer, which just needs a
// logic level), so this goes through Arduino's tone()/noTone() rather than
// digitalWrite().
//
// Disabled for now (see kBuzzerEnabled in Buzzer.cpp) -- both functions
// below currently no-op instead of sounding the piezo. Flip that one
// constant back to re-enable; nothing else needs to change.
//
// Plays a short double-beep notification chime at kNotificationFrequencyHz
// (2705Hz -- this buzzer's measured resonant/loudest frequency). Call once
// from setup(); blocks for its own duration (~320ms total), so don't call
// this from loop().
void playBootBeep();

// Plays three quick beeps -- the remote "buzz this tracker" alert, fired
// from TrackerReporter's MQTT callback when a trackers/{id}/trigger-buzz
// command arrives (see gps-tracker-server's mqtt.TriggerBuzz). Deliberately shorter
// and rhythmically distinct from playBootBeep() so the two are easy to tell
// apart by ear. Blocks for its own duration (~450ms total); the network
// task calling it (not loop()) can tolerate that brief stall.
void playBuzz();
