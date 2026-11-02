/** Reuse concurrent GETs and a brief successful response for the same auth key. */
export function createCoalescedRequest<T>(
  loader: (key: string) => Promise<T>,
  reuseMs = 1500,
  now = () => Date.now()
) {
  let pending: { key: string; promise: Promise<T> } | null = null;
  let cached: { key: string; value: T; fetchedAt: number } | null = null;
  return (key: string): Promise<T> => {
    if (pending?.key === key) return pending.promise;
    if (cached?.key === key && now() - cached.fetchedAt < reuseMs) {
      return Promise.resolve(cached.value);
    }
    const promise = loader(key).then(value => {
      cached = { key, value, fetchedAt: now() };
      return value;
    });
    pending = { key, promise };
    void promise.then(
      () => { if (pending?.promise === promise) pending = null; },
      () => { if (pending?.promise === promise) pending = null; }
    );
    return promise;
  };
}
