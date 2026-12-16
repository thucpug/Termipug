// The only module that talks to Go (window.go.main.App) and the Wails runtime
// (window.runtime). In a plain browser, without window.go, it loads sample data
// from ./mock.ts by dynamic import, so the mock stays out of the main bundle.

import { t } from './i18n.svelte';
import type { Backend, EventMap, GoApp, WailsRuntime } from './types';

declare global {
  interface Window {
    go?: { main?: { App?: GoApp } };
    runtime?: WailsRuntime;
  }
}

let backend: Backend | null = null;

/** Connects to Go, or to the mock in a browser. Call once before anything else. */
export async function initBackend(): Promise<Backend> {
  if (backend) return backend;
  const app = window.go?.main?.App;
  if (app && window.runtime) {
    backend = { app, runtime: window.runtime, mock: false };
  } else {
    const m = await import('./mock');
    backend = m.createMockBackend();
  }
  return backend;
}

export function isMock(): boolean {
  return backend?.mock ?? false;
}

function be(): Backend {
  if (!backend) throw new Error('backend not ready');
  return backend;
}

/** Typed calls into Go. Every method returns a promise; errors are strings in the user's language. */
export const api: GoApp = new Proxy({} as GoApp, {
  get(_t, key: string) {
    return (...args: unknown[]) => {
      const fn = (be().app as unknown as Record<string, (...a: unknown[]) => Promise<unknown>>)[key];
      return fn(...args);
    };
  },
});

/** Subscribe to a Go event. Returns the unsubscribe function. */
export function on<K extends keyof EventMap>(name: K, cb: (data: EventMap[K]) => void): () => void {
  return be().runtime.EventsOnMultiple(name, (d) => cb(d as EventMap[K]), -1);
}

export const win = {
  minimise: () => be().runtime.WindowMinimise(),
  toggleMaximise: () => be().runtime.WindowToggleMaximise(),
  quit: () => be().runtime.Quit(),
};

/** Calls cb with the absolute paths after files are dropped anywhere on the page. */
export function onFileDrop(cb: (paths: string[]) => void): void {
  be().runtime.OnFileDrop((_x, _y, paths) => cb((paths ?? []).filter(Boolean)), false);
}

export async function copyText(text: string): Promise<void> {
  await be().runtime.ClipboardSetText(text);
}

export async function readClipboard(): Promise<string> {
  return (await be().runtime.ClipboardGetText()) ?? '';
}

/** Turns whatever a failed call threw into a message for the user. */
export function errText(e: unknown): string {
  if (typeof e === 'string') return e;
  if (e instanceof Error) return e.message;
  return t('Có lỗi không rõ. Hãy thử lại.');
}

const enc = new TextEncoder();

/** UTF-8 text to base64, for SessionInput. */
export function textToB64(s: string): string {
  return bytesToB64(enc.encode(s));
}

/** Raw bytes (xterm onBinary gives one char per byte) to base64. */
export function binaryToB64(s: string): string {
  const b = new Uint8Array(s.length);
  for (let i = 0; i < s.length; i++) b[i] = s.charCodeAt(i) & 0xff;
  return bytesToB64(b);
}

function bytesToB64(b: Uint8Array): string {
  let bin = '';
  for (let i = 0; i < b.length; i += 0x8000) {
    bin += String.fromCharCode.apply(null, b.subarray(i, i + 0x8000) as unknown as number[]);
  }
  return btoa(bin);
}

/** base64 from session:data to bytes for xterm. */
export function b64ToBytes(b64: string): Uint8Array {
  const bin = atob(b64);
  const out = new Uint8Array(bin.length);
  for (let i = 0; i < bin.length; i++) out[i] = bin.charCodeAt(i);
  return out;
}
