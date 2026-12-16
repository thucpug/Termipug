// Small text and date helpers. Dates follow the chosen language; call them while
// rendering so a language switch redraws them.

import { lang, locale, t } from './i18n.svelte';

/** Lower case without Vietnamese accents, for search. */
export function fold(s: string): string {
  return s
    .toLowerCase()
    .normalize('NFD')
    .replace(/[̀-ͯ]/g, '')
    .replace(/\u0111/g, 'd'); // đ
}

/** user@host, user@host:port, user@[v6]:port. */
const QUICK = /^[^\s@]+@(\[[0-9a-fA-F:.%\w]+\]|[^\s@:[\]]+)(:\d{1,5})?$/;
export function isQuickTarget(s: string): boolean {
  return QUICK.test(s.trim());
}

const pad = (n: number) => String(n).padStart(2, '0');
const hm = (d: Date) => `${pad(d.getHours())}:${pad(d.getMinutes())}`;

/** "14/12" in Vietnamese, "14 Dec" in English. */
function dayMonth(d: Date): string {
  if (lang() === 'vi') return `${pad(d.getDate())}/${pad(d.getMonth() + 1)}`;
  return d.toLocaleDateString(locale(), { day: 'numeric', month: 'short' });
}

function dayDiff(d: Date, now = new Date()): number {
  const a = new Date(d.getFullYear(), d.getMonth(), d.getDate()).getTime();
  const b = new Date(now.getFullYear(), now.getMonth(), now.getDate()).getTime();
  return Math.round((b - a) / 86400000);
}

/** "Hôm nay, 08:12", "Hôm qua, 22:47", "14/12, 09:30", "14/12/2025". */
export function fmtLastUsed(ms: number): string {
  if (!ms) return t('Chưa kết nối');
  const d = new Date(ms);
  const diff = dayDiff(d);
  if (diff === 0) return t('Hôm nay, {0}', hm(d));
  if (diff === 1) return t('Hôm qua, {0}', hm(d));
  if (d.getFullYear() === new Date().getFullYear()) return `${dayMonth(d)}, ${hm(d)}`;
  return fmtDate(ms);
}

/** "Hôm nay 09:02", "Hôm qua 21:30", "14/12 09:28". */
export function fmtWhen(ms: number): string {
  const d = new Date(ms);
  const diff = dayDiff(d);
  if (diff === 0) return t('Hôm nay {0}', hm(d));
  if (diff === 1) return t('Hôm qua {0}', hm(d));
  if (d.getFullYear() === new Date().getFullYear()) return `${dayMonth(d)} ${hm(d)}`;
  return `${fmtDate(ms)} ${hm(d)}`;
}

/** "08:40 hôm nay", "08:40 hôm qua", "08:40 14/12". */
export function fmtSyncTime(ms: number): string {
  const d = new Date(ms);
  const diff = dayDiff(d);
  if (diff === 0) return t('{0} hôm nay', hm(d));
  if (diff === 1) return t('{0} hôm qua', hm(d));
  return t('{0} {1}', hm(d), fmtDate(ms));
}

/** "14/12/2025" in Vietnamese, "14 Dec 2025" in English. */
export function fmtDate(ms: number): string {
  const d = new Date(ms);
  if (lang() === 'vi') return `${pad(d.getDate())}/${pad(d.getMonth() + 1)}/${d.getFullYear()}`;
  return d.toLocaleDateString(locale(), { day: 'numeric', month: 'short', year: 'numeric' });
}

/** "12/2025" in Vietnamese, "Dec 2025" in English. */
export function fmtMonth(ms: number): string {
  const d = new Date(ms);
  if (lang() === 'vi') return `${pad(d.getMonth() + 1)}/${d.getFullYear()}`;
  return d.toLocaleDateString(locale(), { month: 'short', year: 'numeric' });
}

export function fmtClock(ms: number): string {
  return hm(new Date(ms));
}

/** "40 giây", "14 phút", "1 giờ 5 phút"; "40 sec", "14 min", "1 hr 5 min". */
export function fmtDuration(ms: number): string {
  const s = Math.max(0, Math.floor(ms / 1000));
  if (s < 60) return t('{0} giây', s);
  const m = Math.floor(s / 60);
  if (m < 60) return t('{0} phút', m);
  const h = Math.floor(m / 60);
  return m % 60 ? t('{0} giờ {1} phút', h, m % 60) : t('{0} giờ', h);
}

/** ssh-ed25519 -> ED25519, ecdsa-sha2-nistp256 -> ECDSA, ssh-rsa -> RSA. */
export function keyTypeName(t: string): string {
  const s = t.toLowerCase();
  if (s.includes('ed25519')) return 'ED25519';
  if (s.includes('ecdsa')) return 'ECDSA';
  if (s.includes('rsa')) return 'RSA';
  if (s.includes('dss')) return 'DSA';
  return t.toUpperCase();
}

/** SHA256:Kq3vT8mZ…w29xTe */
export function shortFp(fp: string): string {
  const i = fp.indexOf(':');
  const head = i >= 0 ? fp.slice(0, i + 1) : '';
  const body = i >= 0 ? fp.slice(i + 1) : fp;
  if (body.length <= 16) return fp;
  return `${head}${body.slice(0, 8)}…${body.slice(-6)}`;
}

/** Recovery code split into two lines of three groups. */
export function codeLines(code: string): string[] {
  const groups = code.split(/[-\s]+/).filter(Boolean);
  if (groups.length < 4) return [code];
  const half = Math.ceil(groups.length / 2);
  return [groups.slice(0, half).join('-'), groups.slice(half).join('-')];
}

/** "512 byte", "1,5 MB", "12 GB". */
export function fmtBytes(n: number): string {
  if (n < 1024) return t('{0} byte', Math.round(n));
  const units = ['KB', 'MB', 'GB', 'TB'];
  let i = 0;
  n /= 1024;
  for (; n >= 1000 && i < units.length - 1; i++) n /= 1024;
  return `${n.toLocaleString(locale(), { maximumFractionDigits: 1, useGrouping: false })} ${units[i]}`;
}
