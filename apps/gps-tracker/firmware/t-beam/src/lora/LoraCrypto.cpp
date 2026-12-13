#include "LoraCrypto.h"

#include <esp_system.h>
#include <mbedtls/gcm.h>

namespace LoraCrypto {

namespace {
void fillRandom(uint8_t *buf, size_t len)
{
    for (size_t i = 0; i < len; i += 4) {
        uint32_t r = esp_random();
        size_t n = (len - i) < 4 ? (len - i) : 4;
        memcpy(buf + i, &r, n);
    }
}
} // namespace

size_t encrypt(const uint8_t key[kKeyLen], const uint8_t *plain, size_t plainLen, uint8_t *out)
{
    uint8_t *nonce = out;
    uint8_t *cipher = out + kNonceLen;
    uint8_t *tag = cipher + plainLen;

    fillRandom(nonce, kNonceLen);

    mbedtls_gcm_context ctx;
    mbedtls_gcm_init(&ctx);
    int ret = mbedtls_gcm_setkey(&ctx, MBEDTLS_CIPHER_ID_AES, key, kKeyLen * 8);
    if (ret == 0) {
        ret = mbedtls_gcm_crypt_and_tag(&ctx, MBEDTLS_GCM_ENCRYPT, plainLen, nonce, kNonceLen, nullptr, 0, plain, cipher,
                                         kTagLen, tag);
    }
    mbedtls_gcm_free(&ctx);

    return ret == 0 ? kNonceLen + plainLen + kTagLen : 0;
}

size_t decrypt(const uint8_t key[kKeyLen], const uint8_t *cipher, size_t cipherLen, uint8_t *outPlain)
{
    if (cipherLen < kOverhead) {
        return 0;
    }

    const uint8_t *nonce = cipher;
    const uint8_t *ct = cipher + kNonceLen;
    size_t plainLen = cipherLen - kOverhead;
    const uint8_t *tag = ct + plainLen;

    mbedtls_gcm_context ctx;
    mbedtls_gcm_init(&ctx);
    int ret = mbedtls_gcm_setkey(&ctx, MBEDTLS_CIPHER_ID_AES, key, kKeyLen * 8);
    if (ret == 0) {
        ret = mbedtls_gcm_auth_decrypt(&ctx, plainLen, nonce, kNonceLen, nullptr, 0, tag, kTagLen, ct, outPlain);
    }
    mbedtls_gcm_free(&ctx);

    return ret == 0 ? plainLen : 0;
}

} // namespace LoraCrypto
