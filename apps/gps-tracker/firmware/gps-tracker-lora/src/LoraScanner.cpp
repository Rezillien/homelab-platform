#include "LoraScanner.h"

#include <esp_system.h>
#include <string.h>

#include "LoraCrypto.h"

namespace {
constexpr uint8_t kMsgPoll = 1;
constexpr uint8_t kMsgResponse = 2;
constexpr uint8_t kMsgConfigPush = 3;
constexpr size_t kMaxIdLen = 16;
constexpr size_t kMaxSsidLen = 32;     // 802.11 SSID max
constexpr size_t kMaxPasswordLen = 64; // WPA2-PSK passphrase max is 63; round up

struct __attribute__((packed)) MessageHeader {
    uint8_t msgType;
    uint32_t requestId;
};

// destinationId, ssid, password, trackerId, each as a 1-byte length prefix
// followed by that many raw bytes -- simplest thing that can hold four
// variable-length fields without a JSON/protobuf dependency. Max plaintext
// size with every field at its cap: header + 4 length bytes + (16+32+64+16)
// = 5 + 4 + 128 = 137 bytes; +28 bytes of GCM overhead = 165 bytes on air,
// well under the SX1262's 255-byte payload limit but notably longer than a
// poll/response packet's ~33 bytes -- expect a proportionally longer
// time-on-air for this message type (see listenAndHandle()'s doc in
// LoraScanner.h for the actual numbers and why they matter for timeouts).
constexpr size_t kConfigPushMaxPlainLen =
    sizeof(MessageHeader) + (1 + kMaxIdLen) + (1 + kMaxSsidLen) + (1 + kMaxPasswordLen) + (1 + kMaxIdLen);

// Every receive buffer in this file is sized for the largest message type
// (config push) so scan()'s and listenAndHandle()'s buffers can share one
// constant instead of each guessing what might arrive.
constexpr size_t kRadioBufLen = kConfigPushMaxPlainLen + LoraCrypto::kOverhead;

// Appends a 1-byte-length-prefixed copy of s to out, returns bytes written.
// Caller (pushConfig()) is responsible for checking s.length() fits in a
// uint8_t and in the destination buffer before calling this.
size_t packString(uint8_t *out, const String &s)
{
    uint8_t len = (uint8_t)s.length();
    out[0] = len;
    memcpy(out + 1, s.c_str(), len);
    return 1 + len;
}

// Inverse of packString(): reads a 1-byte-length-prefixed string starting at
// in[offset], advances offset past it, and returns false (leaving offset
// unchanged relative to the failure point) if the length prefix or the
// string body would run past inLen -- a malformed or truncated packet,
// which callers should treat as "ignore this packet", not crash on.
bool unpackString(const uint8_t *in, size_t inLen, size_t &offset, String &out)
{
    if (offset >= inLen)
        return false;
    uint8_t len = in[offset];
    if (offset + 1 + len > inLen)
        return false;
    out = String(reinterpret_cast<const char *>(in + offset + 1), len);
    offset += 1 + len;
    return true;
}

// Listen-before-talk: check the channel is clear immediately before
// transmitting, same technique Meshtastic uses ahead of every send (see
// RadioLibInterface::isChannelActive()). Bounded rather than an unbounded
// wait, so a channel that's stuck busy (or a CAD false-positive) can't block
// a caller forever -- if it's still busy after a handful of quick checks, we
// send anyway, on the theory that whatever random backoff got us here
// already did most of the collision-avoidance work and CAD is a second
// layer on top of that, not a substitute for it.
bool sendWithCad(LoraRadio &radio, const uint8_t *data, size_t len, const char *what)
{
    constexpr int kMaxCadAttempts = 5;
    for (int attempt = 0; attempt < kMaxCadAttempts; attempt++) {
        if (!radio.isChannelActive())
            break;
        if (attempt == kMaxCadAttempts - 1) {
            Serial.printf("LoraScanner: channel still busy after %d CAD checks, sending %s anyway\n", kMaxCadAttempts, what);
            break;
        }
        delay(20 + esp_random() % 60);
    }
    return radio.send(data, len);
}
} // namespace

LoraScanner::LoraScanner(LoraRadio &radio, const uint8_t *key) : radio_(radio), key_(key)
{
}

void LoraScanner::setResponseRetries(uint8_t retries, uint32_t retryIntervalMs)
{
    responseRetries_ = retries;
    responseRetryIntervalMs_ = retryIntervalMs;
}

std::vector<LoraDiscoveredDevice> LoraScanner::scan(uint32_t windowMs)
{
    std::vector<LoraDiscoveredDevice> found;

    MessageHeader poll{kMsgPoll, esp_random()};
    Serial.printf("LoraScanner: sending poll, requestId=0x%08x\n", poll.requestId);

    uint8_t cipher[sizeof(MessageHeader) + LoraCrypto::kOverhead];
    size_t cipherLen = LoraCrypto::encrypt(key_, reinterpret_cast<const uint8_t *>(&poll), sizeof(poll), cipher);
    if (cipherLen == 0) {
        Serial.println("LoraScanner: encrypt() failed");
        return found;
    }
    if (!sendWithCad(radio_, cipher, cipherLen, "poll")) {
        Serial.println("LoraScanner: poll send failed");
        return found;
    }

    unsigned long deadline = millis() + windowMs;
    while (millis() < deadline) {
        uint8_t buf[kRadioBufLen];
        // Must exceed our packets' actual time-on-air (~312ms for a 33-byte
        // encrypted POLL at SF9/125kHz) -- RadioLib's receive(timeout) is a
        // hard cutoff on the radio's own internal timer, not "wait for a
        // packet in flight to finish"; a shorter window can structurally
        // never catch a packet that starts mid-window.
        size_t len = radio_.receive(buf, sizeof(buf), 800);
        if (len == 0)
            continue;

        Serial.printf("LoraScanner: got a packet, %u bytes, RSSI=%.0f\n", (unsigned)len, radio_.getLastRssi());

        uint8_t plain[kRadioBufLen];
        size_t plainLen = LoraCrypto::decrypt(key_, buf, len, plain);
        if (plainLen < sizeof(MessageHeader)) {
            Serial.println("LoraScanner: decrypt failed (wrong key, or not one of ours)");
            continue;
        }

        MessageHeader header;
        memcpy(&header, plain, sizeof(header));
        if (header.msgType != kMsgResponse || header.requestId != poll.requestId) {
            Serial.printf("LoraScanner: not a reply to this poll (type=%d, requestId=0x%08x)\n", header.msgType,
                          header.requestId);
            continue;
        }

        size_t idLen = plainLen - sizeof(MessageHeader);
        if (idLen == 0 || idLen > kMaxIdLen)
            continue;

        String id;
        id.reserve(idLen);
        for (size_t i = 0; i < idLen; i++) {
            id += (char)plain[sizeof(MessageHeader) + i];
        }
        Serial.printf("LoraScanner: reply from %s\n", id.c_str());

        bool alreadySeen = false;
        for (auto &d : found) {
            if (d.id == id) {
                alreadySeen = true;
                break;
            }
        }
        if (!alreadySeen) {
            found.push_back({id, radio_.getLastRssi()});
        }
    }

    Serial.printf("LoraScanner: scan done, found %u device(s)\n", (unsigned)found.size());
    return found;
}

LoraListenResult LoraScanner::listenAndHandle(const String &myId, uint32_t listenTimeoutMs)
{
    LoraListenResult result;

    uint8_t buf[kRadioBufLen];
    size_t len = radio_.receive(buf, sizeof(buf), listenTimeoutMs);
    if (len == 0)
        return result;

    Serial.printf("LoraScanner: got a packet while listening, %u bytes, RSSI=%.0f\n", (unsigned)len, radio_.getLastRssi());

    uint8_t plain[kRadioBufLen];
    size_t plainLen = LoraCrypto::decrypt(key_, buf, len, plain);
    if (plainLen < sizeof(MessageHeader)) {
        Serial.println("LoraScanner: decrypt failed (wrong key, or not one of ours)");
        return result;
    }

    MessageHeader header;
    memcpy(&header, plain, sizeof(header));

    if (header.msgType == kMsgPoll) {
        respondToPoll(myId, header.requestId);
        result.event = LoraListenEvent::kAnsweredPoll;
        return result;
    }

    if (header.msgType == kMsgConfigPush) {
        size_t offset = sizeof(header);
        String destinationId, ssid, password, trackerId;
        if (!unpackString(plain, plainLen, offset, destinationId) || !unpackString(plain, plainLen, offset, ssid) ||
            !unpackString(plain, plainLen, offset, password) || !unpackString(plain, plainLen, offset, trackerId)) {
            Serial.println("LoraScanner: config push packet malformed/truncated, ignoring");
            return result;
        }

        if (destinationId != myId) {
            Serial.printf("LoraScanner: config push addressed to %s, not us (%s), ignoring\n", destinationId.c_str(),
                          myId.c_str());
            return result;
        }

        Serial.printf("LoraScanner: config push for us -- new ssid=\"%s\", trackerId=%s\n", ssid.c_str(),
                      trackerId.c_str());
        result.event = LoraListenEvent::kConfigReceived;
        result.config.ssid = ssid;
        result.config.password = password;
        result.config.trackerId = trackerId;
        return result;
    }

    Serial.printf("LoraScanner: unrecognized message type %d, ignoring\n", header.msgType);
    return result;
}

void LoraScanner::respondToPoll(const String &myId, uint32_t requestId)
{
    Serial.printf("LoraScanner: heard a poll (requestId=0x%08x), replying as %s\n", requestId, myId.c_str());

    // Random backoff so multiple devices answering the same poll don't all
    // transmit in the same instant. This has to be wide relative to a
    // reply's actual time-on-air (~312ms at SF9/125kHz) or it barely helps:
    // two replies collide (and both are lost -- LoRa has no collision
    // detection, they just garble each other) whenever their airtime
    // overlaps, which for a uniform backoff over [0,T) happens with
    // probability 1-((T-D)/T)^2 where D is the time-on-air. At the old
    // T=400ms that's ~95% for just two devices -- collisions were the
    // default outcome, not the exception, which is why scans basically
    // never returned more than one tracker even with several in range.
    // T=3000ms brings that down to ~20% for two devices; scan()'s window
    // was widened to match (see LoraScanner.h).
    delay(esp_random() % 3000);

    size_t idLen = myId.length() > kMaxIdLen ? kMaxIdLen : myId.length();
    uint8_t response[sizeof(MessageHeader) + kMaxIdLen];
    MessageHeader respHeader{kMsgResponse, requestId};
    memcpy(response, &respHeader, sizeof(respHeader));
    memcpy(response + sizeof(respHeader), myId.c_str(), idLen);

    uint8_t cipher[sizeof(MessageHeader) + kMaxIdLen + LoraCrypto::kOverhead];
    size_t cipherLen = LoraCrypto::encrypt(key_, response, sizeof(respHeader) + idLen, cipher);
    if (cipherLen == 0) {
        Serial.println("LoraScanner: encrypt() failed");
        return;
    }

    bool ok = sendWithCad(radio_, cipher, cipherLen, "response");
    Serial.printf("LoraScanner: reply send %s\n", ok ? "ok" : "failed");

    // Blind redundancy: extra copies of the exact same (already-encrypted)
    // response. There's no return trip in this protocol -- the scanner
    // never tells us whether a reply actually arrived -- so unlike
    // Meshtastic's ACK-driven retry, this can't be conditional on failure;
    // it's just more chances for one copy to land in a scan window that
    // isn't colliding with another tracker's reply. The scanner dedups by
    // id, so harmless if more than one copy gets through. Off by default
    // (responseRetries_ == 0); see setResponseRetries().
    for (uint8_t i = 0; i < responseRetries_; i++) {
        delay(esp_random() % (responseRetryIntervalMs_ + 1));
        bool retryOk = sendWithCad(radio_, cipher, cipherLen, "response retry");
        Serial.printf("LoraScanner: reply retry %u/%u send %s\n", (unsigned)(i + 1), (unsigned)responseRetries_,
                      retryOk ? "ok" : "failed");
    }
}

bool LoraScanner::pushConfig(const String &destinationId, const TrackerConfigPush &config)
{
    if (destinationId.length() > kMaxIdLen || config.ssid.length() > kMaxSsidLen ||
        config.password.length() > kMaxPasswordLen || config.trackerId.length() > kMaxIdLen) {
        Serial.println("LoraScanner: pushConfig() a field is too long, aborting");
        return false;
    }

    uint8_t plain[kConfigPushMaxPlainLen];
    size_t offset = 0;

    MessageHeader header{kMsgConfigPush, esp_random()};
    memcpy(plain + offset, &header, sizeof(header));
    offset += sizeof(header);

    offset += packString(plain + offset, destinationId);
    offset += packString(plain + offset, config.ssid);
    offset += packString(plain + offset, config.password);
    offset += packString(plain + offset, config.trackerId);

    Serial.printf("LoraScanner: sending config push to %s (requestId=0x%08x)\n", destinationId.c_str(), header.requestId);

    uint8_t cipher[kConfigPushMaxPlainLen + LoraCrypto::kOverhead];
    size_t cipherLen = LoraCrypto::encrypt(key_, plain, offset, cipher);
    if (cipherLen == 0) {
        Serial.println("LoraScanner: pushConfig() encrypt() failed");
        return false;
    }

    bool ok = sendWithCad(radio_, cipher, cipherLen, "config push");
    Serial.printf("LoraScanner: config push send %s\n", ok ? "ok" : "failed");
    return ok;
}
