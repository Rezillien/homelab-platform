# Architecture

How `t-beam-new-arch` is put together after the directory-per-concern
refactor. See `README.md` for the per-feature explanations (GPS, sleep,
status screen, regulatory constraints); this file is about how the pieces
connect at runtime. All diagrams reflect the actual current code, not a
target/aspirational design.

## 1. Module map

Every concern lives in its own directory under `src/`; `main.cpp` is the
only file at the top level, and it's wiring, not logic. Arrows are
`#include`/call dependencies.

```mermaid
flowchart TD
    main["main.cpp"]

    subgraph gpsMod["src/gps"]
        gps["GpsReader"]
    end

    subgraph loraMod["src/lora (vendored)"]
        loraRadio["LoraRadio"]
        loraScanner["LoraScanner"]
        loraCrypto["LoraCrypto"]
        loraPins["LoraPins"]
    end

    subgraph powerMod["src/power"]
        power["PowerInit"]
    end

    subgraph sleepMod["src/sleep"]
        sleepC["SleepControl"]
    end

    subgraph displayMod["src/display"]
        display["StatusDisplay"]
    end

    subgraph networkMod["src/network (vendored)"]
        netTask["NetworkTask"]
        tracker["TrackerReporter"]
    end

    subgraph configMod["src/configManagement"]
        configStore["ConfigStore"]
        rwlock["RwLock"]
        runtimeConfig["RuntimeConfig"]
        configH["Config.h (compile-time defaults)"]
    end

    main --> gps
    main --> loraRadio
    main --> loraScanner
    main --> loraPins
    main --> power
    main --> sleepC
    main --> display
    main --> netTask
    main --> tracker
    main --> configStore

    loraScanner --> loraRadio
    loraScanner --> loraCrypto
    loraPins --> loraRadio

    sleepC --> power
    sleepC --> display

    netTask --> tracker
    netTask --> configStore
    netTask --> gps
    netTask --> loraScanner

    tracker --> runtimeConfig
    configStore --> rwlock
    configStore --> runtimeConfig
    configStore --> configH
```

## 2. Dual-core runtime

Two FreeRTOS tasks, one per core, each owning a disjoint set of hardware so
neither needs to lock around it: LoRa radio (SPI) and GPS (UART) belong to
core 1's task exclusively; WiFi/MQTT belong to core 0's task exclusively.
`ConfigStore` is the one thing both tasks touch, so it's the one thing
that's actually synchronized (see diagram 3).

```mermaid
flowchart TB
    subgraph core1["Core 1 -- Arduino loopTask, priority 1 (main.cpp)"]
        direction TB
        c1a["wasSleepButtonPressed()"] --> c1b["pumpGps() / publishGpsFix()"]
        c1b --> c1c["loraScanner.listenAndHandle()\n(blocks up to ~2s)"]
        c1c --> c1d["renderStatusDisplay()\n(every 500ms)"]
        c1d --> c1a
    end

    subgraph core0["Core 0 -- network task, priority 1, pinned (NetworkTask.cpp)"]
        direction TB
        c0a["reporter.loop()\n(WiFi/MQTT reconnect + mqttClient_.loop())"] --> c0b["snapshot() + diff vs. lastApplied\n-> reporter.applyConfig() + tryConnectWifi() if changed"]
        c0b --> c0c["reportLocation()\nevery reportIntervalMs, if GPS has a fix"]
        c0c --> c0a
    end

    cs[("ConfigStore\n(RwLock-guarded RuntimeConfig)")]

    c1c -. "kConfigReceived:\napplyConfigPush()" .-> cs
    cs -. snapshot .-> c0b
    c0b -. "result via configResultQueue\n(only if applyConfigPush is waiting)" .-> c1c
```

## 3. `ConfigStore`: concurrent reads, exclusive writes

`RwLock` (`src/configManagement/RwLock.h`) is a classic two-mutex +
reader-count construction -- FreeRTOS has no native reader-writer lock. Any
number of readers proceed concurrently; a writer gets exclusive access and
blocks new readers until it's done. Both the LoRa task's `applyConfigPush()`
and the network task's own periodic check go through `update()`/`snapshot()`
-- neither needs its own locking.

```mermaid
sequenceDiagram
    participant MainLoop as loop() (Core 1)
    participant Net as network task (Core 0)
    participant CS as ConfigStore
    participant Lock as RwLock
    participant NVS as NVS (Preferences)

    MainLoop->>CS: update(mutator) -- e.g. new trackerId/ssid/password
    CS->>Lock: lockWrite()
    Note over Lock: blocks until no readers<br/>and no other writer hold it
    Lock-->>CS: exclusive access
    CS->>CS: mutator(config_)
    CS->>NVS: persist()
    CS->>Lock: unlockWrite()

    par concurrent reads, any time, from either task
        Net->>CS: snapshot()
        CS->>Lock: lockRead()
        Lock-->>CS: concurrent access (no other writer active)
        CS-->>Net: copy of RuntimeConfig
        CS->>Lock: unlockRead()
    and
        MainLoop->>CS: snapshot() (e.g. for display)
        CS->>Lock: lockRead()
        Lock-->>CS: concurrent access
        CS-->>MainLoop: copy of RuntimeConfig
        CS->>Lock: unlockRead()
    end
```

## 4. `RwLock` internals: how the mutex actually works

`RwLock` (`src/configManagement/RwLock.h`/`.cpp`) is built from **three
plain FreeRTOS mutexes** -- there's no native reader-writer primitive to
reach for:

- **`readerCountMutex_`** -- guards nothing but the `readerCount_` integer.
  Held only very briefly, just long enough to inspect/update the count.
- **`resourceMutex_`** -- the *real* lock. Whoever holds it has exclusive
  access to `config_`. A writer takes/gives it directly. Readers take/give
  it collectively: **the first reader in takes it on behalf of the whole
  group, and the last reader out gives it back.** That's the trick that
  makes concurrent reads free: readers 2..N just increment a counter and
  proceed -- they never touch `resourceMutex_` at all, because reader #1
  already holds it for them.
- **`turnstile_`** -- exists purely to prevent writer starvation (see
  below). Both `lockRead()` and `lockWrite()` pass through it.

```cpp
void lockRead() {
    take(turnstile_); give(turnstile_); // checkpoint -- see lockWrite()

    take(readerCountMutex_);
    if (++readerCount_ == 1) take(resourceMutex_); // first reader locks out writers
    give(readerCountMutex_);
}
void unlockRead() {
    take(readerCountMutex_);
    if (--readerCount_ == 0) give(resourceMutex_); // last reader lets a writer in
    give(readerCountMutex_);
}
void lockWrite() {
    take(turnstile_);        // closes the gate to new readers/writers...
    take(resourceMutex_);    // ...for as long as it takes existing readers to drain
    give(turnstile_);        // ...then reopens it -- we already have exclusive access
}
void unlockWrite() { give(resourceMutex_); }
```

**Why `turnstile_` exists.** With just `readerCountMutex_` +
`resourceMutex_`, nothing stops a brand-new reader from joining the group
as long as *any* reader is still active -- a continuous stream of readers
could keep `readerCount_` above zero forever and a waiting writer would
never get `resourceMutex_`. `turnstile_` closes that gap: a writer holds it
for the entire time it's waiting for `resourceMutex_`, and `lockRead()`
has to pass through the same turnstile before it's even allowed to look at
`readerCount_`. So the instant a writer starts waiting, every *new* reader
queues up behind it instead of slipping into the active group -- meaning
`readerCount_` can only count down from there, and the writer is
guaranteed to get in once it hits zero. This is the standard "no-starve"
readers-writer construction (sometimes called the third readers-writers
problem's solution), not the textbook-simplest one.

### Scenario walkthrough

Two readers (e.g. the network task's own `snapshot()` and `loop()`'s
`snapshot()` for the status display), a writer (`applyConfigPush()` ->
`update()`), and a third reader that shows up *after* the writer is
already waiting -- the exact case the turnstile is there for:

```mermaid
sequenceDiagram
    participant R1 as Reader A (snapshot)
    participant R2 as Reader B (snapshot)
    participant R3 as Reader C (arrives after W starts waiting)
    participant W as Writer (update)
    participant T as turnstile_
    participant RCM as readerCountMutex_
    participant Res as resourceMutex_

    Note over R1,W: Start: readerCount_ = 0, everything free

    R1->>T: take, give (checkpoint -- clear)
    R1->>RCM: take
    Note right of R1: ++readerCount_ -> 1 (first reader)
    R1->>Res: take (on behalf of the whole reader group)
    R1->>RCM: give
    Note over R1: R1 reading config_

    R2->>T: take, give (checkpoint -- clear)
    R2->>RCM: take
    Note right of R2: ++readerCount_ -> 2, count != 1, skip Res
    R2->>RCM: give
    Note over R1,R2: R1 and R2 read config_ concurrently -- no blocking between them

    W->>T: take (lockWrite: closes the gate)
    W->>Res: take
    Note over W: BLOCKS on Res -- held by the reader group. T stays held meanwhile.

    R3->>T: take
    Note over R3: BLOCKS immediately on T -- can't even reach readerCount_ yet
    Note over R3: this is the fix: R3 can no longer join the active reader group

    R1->>RCM: take
    Note right of R1: --readerCount_ -> 1, still > 0, Res stays held
    R1->>RCM: give
    Note over R1: R1 done

    R2->>RCM: take
    Note right of R2: --readerCount_ -> 0, last reader out
    R2->>Res: give
    R2->>RCM: give
    Note over R2: R2 done -- readers have fully drained

    Res-->>W: acquired
    W->>T: give (lockWrite done -- reopens the gate)
    Note over W: EXCLUSIVE access -- mutates config_, persists to NVS

    T-->>R3: acquired (was queued this whole time)
    R3->>RCM: take
    Note right of R3: ++readerCount_ -> 1
    R3->>Res: take
    Note over R3: BLOCKS on Res -- W still holds it (this block is fine/expected)

    W->>Res: give (unlockWrite)
    Res-->>R3: acquired
    R3->>RCM: give
    Note over R3: R3 reading config_
```

```mermaid
stateDiagram-v2
    [*] --> Idle
    Idle --> ReadLocked : lockRead() by 1st reader
    ReadLocked --> ReadLocked : lockRead()/unlockRead() by 2nd..Nth reader (count only)
    ReadLocked --> Idle : unlockRead() by the last reader
    Idle --> WriteLocked : lockWrite()
    WriteLocked --> Idle : unlockWrite()

    note right of ReadLocked
        lockWrite() callers wait for
        the last reader to exit.
        Once one starts waiting, no
        *new* reader can join here --
        see turnstile_ above.
    end note
    note right of WriteLocked
        lockRead() and lockWrite() callers
        block here until unlockWrite()
    end note
```

### The scenarios, spelled out

1. **Two reads overlap** (e.g. the network task's periodic `snapshot()` and
   `loop()`'s `snapshot()` for the display, happening to land at the same
   moment) -- no blocking at all. Both pass straight through the
   (uncontended) turnstile, and the second reader just increments
   `readerCount_` and returns; it never touches `resourceMutex_`.
2. **A write arrives while reads are in flight** -- `lockWrite()` closes
   `turnstile_` and then blocks on `resourceMutex_`, which the reader group
   is holding. It's released only when the *last* active reader calls
   `unlockRead()` (count hits 0) -- individual readers finishing doesn't
   unblock the writer until all of them have.
3. **A read arrives while a writer is waiting** -- this is the case that
   used to starve the writer. Now the incoming reader blocks immediately at
   `take(turnstile_)`, before it ever touches `readerCount_` -- it can't
   join the active reader group at all, so it can't extend the writer's
   wait. It's admitted only after the writer reopens the turnstile (right
   after acquiring `resourceMutex_`), and then blocks normally on
   `resourceMutex_` like any reader arriving during a write.
4. **Two writers contend** -- `applyConfigPush()` from the LoRa task and,
   in the future, an MQTT-triggered `update()` call. The second writer
   blocks on `take(turnstile_)` until the first releases it (right after
   acquiring `resourceMutex_`, not after the whole write finishes) -- so
   the second writer, and any reader that shows up after it, queue up in
   arrival order rather than readers being able to cut the line.
5. **Not reentrant -- don't nest calls.** A task must never call
   `lockRead()` and then `lockWrite()` (or `lockWrite()` twice) before
   unlocking, even indirectly through a nested function call -- that would
   deadlock against itself, since these are plain non-recursive FreeRTOS
   mutexes. `ConfigStore::update()`'s `persist()` call happens to be safe
   today because it only touches `config_` and NVS directly, never calls
   back into `snapshot()`/`update()` -- worth keeping in mind if
   `ConfigStore` ever grows methods that call each other.

## 5. End-to-end: receiving a LoRa config push

The full path from a Cardputer-initiated config push to it taking effect --
ties together `LoraScanner`, `ConfigStore`, the request/result queues in
`NetworkTask.cpp`, and `TrackerReporter`.

```mermaid
sequenceDiagram
    participant CP as Cardputer (LoRa)
    participant MainLoop as loop() (Core 1)
    participant Disp as StatusDisplay
    participant Apply as applyConfigPush()
    participant CS as ConfigStore
    participant ReqQ as configApplyRequestQueue
    participant Net as networkTaskBody (Core 0)
    participant TR as TrackerReporter
    participant ResQ as configResultQueue

    CP->>MainLoop: encrypted config push over LoRa
    MainLoop->>MainLoop: loraScanner.listenAndHandle() decodes -> kConfigReceived
    MainLoop->>Disp: renderConfigReceived(trackerId, ssid)
    MainLoop->>Apply: applyConfigPush(config, timeout)
    Apply->>CS: update(): set trackerId/wifiSsid/wifiPassword
    CS->>CS: persist() to NVS (write-locked)
    Apply->>ReqQ: send signal
    Apply->>ResQ: block on receive (up to timeout)

    Net->>ReqQ: receive signal
    Net->>CS: snapshot()
    Net->>TR: applyConfig(current)<br/>(disconnects WiFi/MQTT)
    Net->>TR: tryConnectWifi(kConfigPushWifiTryMs)
    TR-->>Net: connected: true/false
    Net->>ResQ: send result

    ResQ-->>Apply: connected result
    Apply-->>MainLoop: return connected
    MainLoop->>Disp: renderConfigApplyResult(connected, ip)
```
