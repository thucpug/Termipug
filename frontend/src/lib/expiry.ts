// Rental end dates of VPS. A date is a plain calendar day "YYYY-MM-DD" with no
// time or zone; day counts go through UTC so daylight saving never adds an hour.

import { t } from './i18n.svelte';

const DAY = 86400000;
const RE = /^(\d{4})-(\d{2})-(\d{2})$/;
const pad = (n: number) => String(n).padStart(2, '0');

/** Days of a month, m from 1 to 12. */
const monthDays = (y: number, m: number) => new Date(Date.UTC(y, m, 0)).getUTCDate();

function parse(s: string): [number, number, number] | null {
  const m = RE.exec(s);
  if (!m) return null;
  const [y, mo, d] = [Number(m[1]), Number(m[2]), Number(m[3])];
  if (mo < 1 || mo > 12 || d < 1 || d > monthDays(y, mo)) return null;
  return [y, mo, d];
}

const fmt = (y: number, m: number, d: number) => `${String(y).padStart(4, '0')}-${pad(m)}-${pad(d)}`;

export const isDate = (s: string) => parse(s) !== null;

/** The local calendar date of now, "YYYY-MM-DD". */
export function today(now = new Date()): string {
  return fmt(now.getFullYear(), now.getMonth() + 1, now.getDate());
}

/** Adds months; the day sticks to the month's end: 31 Jan + 1 = 28/29 Feb. */
export function addMonths(s: string, n: number): string {
  const p = parse(s);
  if (!p) return s;
  const total = p[0] * 12 + (p[1] - 1) + n;
  const y = Math.floor(total / 12), m = (total % 12) + 1;
  return fmt(y, m, Math.min(p[2], monthDays(y, m)));
}

export const addYears = (s: string, n: number) => addMonths(s, 12 * n);

/** Adds days. */
export function addDays(s: string, n: number): string {
  const p = parse(s);
  if (!p) return s;
  const d = new Date(Date.UTC(p[0], p[1] - 1, p[2]) + n * DAY);
  return fmt(d.getUTCFullYear(), d.getUTCMonth() + 1, d.getUTCDate());
}

/** Days from `from` to `to`: 0 the same day, negative when `to` is earlier. NaN if either is not a date. */
export function daysBetween(from: string, to: string): number {
  const a = parse(from), b = parse(to);
  if (!a || !b) return NaN;
  return Math.round((Date.UTC(b[0], b[1] - 1, b[2]) - Date.UTC(a[0], a[1] - 1, a[2])) / DAY);
}

/** Within this many days the card shows the count; within URGENT it turns to a warning. */
export const SOON = 30;
export const URGENT = 7;

/** Call while rendering: the text is in the current language. */
export interface Expiry {
  days: number; // left; negative = overdue
  text: string; // "còn 12 ngày", "hết hạn hôm nay", "quá hạn 3 ngày"
  urgent: boolean;
}

/** What to say about a rental end, or null when it is unknown or more than SOON days away. */
export function expiry(date: string, now: string): Expiry | null {
  const days = daysBetween(now, date);
  if (Number.isNaN(days) || days > SOON) return null;
  const text = days > 0 ? t('còn {0} ngày', days) : days === 0 ? t('hết hạn hôm nay') : t('quá hạn {0} ngày', -days);
  return { days, text, urgent: days <= URGENT };
}
