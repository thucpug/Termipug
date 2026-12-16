// Loads a module once, on first use, and keeps the promise so {#await} does not flicker.
export function lazy<T>(load: () => Promise<T>): () => Promise<T> {
  let p: Promise<T> | null = null;
  return () => (p ??= load().catch((e) => {
    p = null;
    throw e;
  }));
}
