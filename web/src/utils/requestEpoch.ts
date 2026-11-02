/**
 * Only the most recently issued request for a view may update that view.
 * Invalidation also protects against late responses after route changes/unmount.
 */
export function createRequestEpoch() {
  let epoch = 0;
  return {
    issue: () => ++epoch,
    isCurrent: (request: number) => request === epoch,
    invalidate: () => { epoch++; }
  };
}
