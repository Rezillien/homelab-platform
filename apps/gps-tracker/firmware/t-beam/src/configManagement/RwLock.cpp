#include "RwLock.h"

RwLock::RwLock()
    : turnstile_(xSemaphoreCreateBinary()), readerCountMutex_(xSemaphoreCreateBinary()),
      resourceMutex_(xSemaphoreCreateBinary())
{
    // Binary semaphores start empty (unavailable), unlike
    // xSemaphoreCreateMutex()'s "available" default -- give each once here
    // so first use behaves the way a fresh mutex would have.
    xSemaphoreGive(turnstile_);
    xSemaphoreGive(readerCountMutex_);
    xSemaphoreGive(resourceMutex_);
}

RwLock::~RwLock()
{
    vSemaphoreDelete(turnstile_);
    vSemaphoreDelete(readerCountMutex_);
    vSemaphoreDelete(resourceMutex_);
}

void RwLock::lockRead()
{
    // Pass through the turnstile and immediately release it -- this is
    // purely a checkpoint. If a writer is currently holding it (see
    // lockWrite() below), this blocks until that writer has acquired
    // resourceMutex_ and let go, which is exactly what stops a stream of
    // readers from perpetually cutting in front of a waiting writer.
    xSemaphoreTake(turnstile_, portMAX_DELAY);
    xSemaphoreGive(turnstile_);

    xSemaphoreTake(readerCountMutex_, portMAX_DELAY);
    if (++readerCount_ == 1) {
        // First reader in: block out any writer for the whole group of
        // concurrent readers that follow.
        xSemaphoreTake(resourceMutex_, portMAX_DELAY);
    }
    xSemaphoreGive(readerCountMutex_);
}

void RwLock::unlockRead()
{
    xSemaphoreTake(readerCountMutex_, portMAX_DELAY);
    if (--readerCount_ == 0) {
        // Last reader out: let a waiting writer in.
        xSemaphoreGive(resourceMutex_);
    }
    xSemaphoreGive(readerCountMutex_);
}

void RwLock::lockWrite()
{
    // Hold the turnstile for as long as it takes to get resourceMutex_ --
    // any reader or writer that arrives in the meantime queues behind us
    // instead of jumping ahead. Only release it once we actually have
    // resourceMutex_, so from this point on readerCount_ can only drain
    // toward 0 (no new reader can join the group), guaranteeing we get in.
    xSemaphoreTake(turnstile_, portMAX_DELAY);
    xSemaphoreTake(resourceMutex_, portMAX_DELAY);
    xSemaphoreGive(turnstile_);
}

void RwLock::unlockWrite() { xSemaphoreGive(resourceMutex_); }
