#pragma once

#include <freertos/FreeRTOS.h>
#include <freertos/semphr.h>

// Readers-writer lock built on three FreeRTOS binary semaphores --
// FreeRTOS has no native RW lock primitive. Any number of readers may hold
// this concurrently; a writer gets exclusive access: lockWrite() blocks
// until every current reader has released, and blocks any new reader or
// writer until unlockWrite(). Used by ConfigStore (see ConfigStore.h) so
// reading the current config from any task never blocks another reader,
// while a config change from the LoRa task or the network task is never
// applied half-written.
//
// Binary semaphores, deliberately not xSemaphoreCreateMutex(): resourceMutex_
// is taken by whichever task happens to be the *first* reader in a group
// and given by whichever task happens to be the *last* reader out (see
// lockRead()/unlockRead() in RwLock.cpp) -- ConfigStore is read from both
// the main loop task and the network task, so those are routinely two
// different tasks. A real FreeRTOS mutex tracks ownership for priority
// inheritance and asserts (crashes) if given back by a task other than the
// one that took it; a binary semaphore has no such ownership concept, which
// is what this cross-task handoff actually needs.
//
// This is the "no-starve" / fair variant, not the textbook-simplest one.
// The simplest construction (just readerCountMutex_ + resourceMutex_ below)
// lets a continuous stream of readers starve out a waiting writer
// indefinitely, since nothing stops a new reader from joining the group as
// long as at least one reader is still active. turnstile_ closes that gap:
// both lockRead() and lockWrite() pass through it, and a writer holds it
// for the whole time it's waiting for resourceMutex_ -- so once a writer
// starts waiting, no *new* reader can join the group (they queue on
// turnstile_ instead), which guarantees readerCount_ can only drain to 0
// from there and the writer gets in. See RwLock.cpp for the full mechanics.
class RwLock {
  public:
    RwLock();
    ~RwLock();

    RwLock(const RwLock &) = delete;
    RwLock &operator=(const RwLock &) = delete;

    void lockRead();
    void unlockRead();
    void lockWrite();
    void unlockWrite();

  private:
    SemaphoreHandle_t turnstile_;        // gates entry for both readers and writers -- see the class comment
    SemaphoreHandle_t readerCountMutex_; // guards readerCount_ below
    SemaphoreHandle_t resourceMutex_;    // held by a writer, or by the first reader on behalf of the whole group
    int readerCount_ = 0;
};

// RAII helpers -- prefer these over calling lock*/unlock* directly so an
// early return can't leave the lock held.
class ReadGuard {
  public:
    explicit ReadGuard(const RwLock &lock) : lock_(const_cast<RwLock &>(lock)) { lock_.lockRead(); }
    ~ReadGuard() { lock_.unlockRead(); }

    ReadGuard(const ReadGuard &) = delete;
    ReadGuard &operator=(const ReadGuard &) = delete;

  private:
    RwLock &lock_;
};

class WriteGuard {
  public:
    explicit WriteGuard(RwLock &lock) : lock_(lock) { lock_.lockWrite(); }
    ~WriteGuard() { lock_.unlockWrite(); }

    WriteGuard(const WriteGuard &) = delete;
    WriteGuard &operator=(const WriteGuard &) = delete;

  private:
    RwLock &lock_;
};
