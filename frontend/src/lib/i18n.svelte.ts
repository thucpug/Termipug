// Text in the chosen language. The Vietnamese text in the code is the key; en.ts
// holds the English. scripts/check-i18n.mjs fails when something is missing.

export type Lang = 'vi' | 'en';
type Entry = string | ((...args: (string | number)[]) => string);

let dict = $state.raw<Record<string, Entry> | null>(null); // null: Vietnamese

export function lang(): Lang {
  return dict ? 'en' : 'vi';
}

/** For dates and numbers. */
export function locale(): string {
  return dict ? 'en-GB' : 'vi-VN';
}

/** English is its own chunk, loaded only when it is used. */
export async function setLang(l: Lang): Promise<void> {
  dict = l === 'en' ? (await import('./en')).default : null;
  document.documentElement.lang = l;
}

/** Translates text and fills in {0}, {1}... An English entry may be a function, for plurals. */
export function t(text: string, ...args: (string | number)[]): string {
  const e = dict?.[text] ?? text;
  if (typeof e === 'function') return e(...args);
  return args.length ? e.replace(/\{(\d)\}/g, (_, i) => String(args[+i] ?? '')) : e;
}
