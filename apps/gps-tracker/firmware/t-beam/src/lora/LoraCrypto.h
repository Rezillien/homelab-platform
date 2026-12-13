#pragma once

#include <Arduino.h>

// AES-256-GCM helpers for LoraScanner's packets: authenticated encryption
// (confidentiality + tamper detection) with a single shared key baked into
// every device. This is a "keep casual listeners out" measure, not a
// hardened security boundary -- anyone with firmware access has the same
// key every other device does, by design (see gps-tracker-lora/README.md).
namespace LoraCrypto {

constexpr size_t kKeyLen = 32;   // AES-256
constexpr size_t kNonceLen = 12; // GCM standard nonce size
constexpr size_t kTagLen = 16;   // GCM auth tag
constexpr size_t kOverhead = kNonceLen + kTagLen;

// Encrypts `plainLen` bytes from `plain` into `out`, which must be at least
// plainLen + kOverhead bytes: [12-byte random nonce][ciphertext][16-byte
// tag]. Returns the total length written, or 0 on failure. Generates a
// fresh random nonce every call -- required for GCM's security guarantees,
// never reuse a nonce with the same key.
size_t encrypt(const uint8_t key[kKeyLen], const uint8_t *plain, size_t plainLen, uint8_t *out);

// Decrypts a buffer produced by encrypt(). `outPlain` must be at least
// cipherLen - kOverhead bytes. Returns the plaintext length, or 0 if the
// packet is too short or authentication fails (wrong key, or the packet
// was corrupted/tampered with) -- callers should treat 0 as "not a valid
// message for us" and ignore it, not retry.
size_t decrypt(const uint8_t key[kKeyLen], const uint8_t *cipher, size_t cipherLen, uint8_t *outPlain);

} // namespace LoraCrypto
