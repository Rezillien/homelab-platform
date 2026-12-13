#pragma once

#include <Arduino.h>
#include <functional>

#include "RuntimeConfig.h"
#include "RwLock.h"

// Single source of truth for every runtime-configurable setting, safe to
// read and write from multiple FreeRTOS tasks concurrently -- on t-beam,
// that's the LoRa listener (main.cpp's loop(), applying a config push) and
// the network task (NetworkTask.cpp, reading it every iteration, and
// applying anything it finds changed). snapshot() takes a read lock (any
// number of readers run concurrently, see RwLock.h); update() takes a
// write lock (blocks until it has exclusive access, so a reader never sees
// a torn/half-written struct).
class ConfigStore {
  public:
    static ConfigStore &instance();

    ConfigStore(const ConfigStore &) = delete;
    ConfigStore &operator=(const ConfigStore &) = delete;

    // Seeds from Config.h's compiled-in defaults, then overlays whatever's
    // persisted in NVS (own "tconfig" Preferences namespace -- distinct
    // from any other NVS use in this firmware). Generates and persists a
    // MAC-derived trackerId if none is stored yet. Call once from setup(),
    // before anything else reads config.
    void begin();

    // Concurrent-read path: takes a read lock, copies the whole struct,
    // releases the lock. Safe to call as often as needed from any task --
    // this is the only way anything outside ConfigStore itself sees the
    // current config.
    RuntimeConfig snapshot() const;

    // Blocking-write path: takes an exclusive write lock, lets `mutator`
    // change whatever fields it wants, persists the result to NVS, then
    // releases the lock. Both the LoRa config-push path (applyConfigPush()
    // in NetworkTask.cpp) and any future MQTT-triggered config change call
    // through here -- neither needs its own locking or its own NVS
    // persistence.
    void update(const std::function<void(RuntimeConfig &)> &mutator);

  private:
    ConfigStore() = default;

    // Writes config_ to NVS. Caller must already hold the write lock.
    void persist() const;

    mutable RwLock lock_;
    RuntimeConfig config_;
};

// Deterministic 6-uppercase-letter label derived from this device's factory
// MAC (efuse), e.g. "QXVTMK" -- same device always yields the same label.
// Used by ConfigStore::begin() as the trackerId default when nothing's
// persisted yet.
String trackerLabelFromMac();
