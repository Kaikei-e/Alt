/**
 * FIFO async mutex helpers for serializing concurrent token operations.
 */

export class AsyncMutex {
  private tail: Promise<void> = Promise.resolve();

  async runExclusive<T>(fn: () => Promise<T>): Promise<T> {
    const previous = this.tail;
    let release!: () => void;
    this.tail = new Promise<void>((resolve) => {
      release = resolve;
    });

    await previous;
    try {
      return await fn();
    } finally {
      release();
    }
  }
}

const secretManagerMutexes = new WeakMap<object, AsyncMutex>();

/**
 * Returns the shared mutex bound to a SecretManager instance so separate
 * usecases sharing it cannot interleave token rotation and writes.
 */
export function getSecretManagerMutex(secretManager: object): AsyncMutex {
  let mutex = secretManagerMutexes.get(secretManager);
  if (!mutex) {
    mutex = new AsyncMutex();
    secretManagerMutexes.set(secretManager, mutex);
  }
  return mutex;
}
