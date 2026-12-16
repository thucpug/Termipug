// Colours addresses and trouble words in plain output. It only decorates what is
// on screen, never the data, so programs, copying and logs are not affected.

import type { IBufferLine, IDecoration, IMarker, Terminal } from '@xterm/xterm';
import type { TermTheme } from './themes';

const OCTET = '(?:25[0-5]|2[0-4]\\d|1?\\d?\\d)';
// groups: 1 address, 2 error, 3 warning
const WORDS = new RegExp(
  `(?<![\\d.])(${OCTET}(?:\\.${OCTET}){3}(?::\\d{1,5}|/\\d{1,2})?)(?![\\d.]*\\d)` +
    '|\\b(errors?|fail(?:ed|ure)?|fatal|critical|denied|refused|exception|panic|unreachable)\\b' +
    '|\\b(warn(?:ing)?s?|deprecated|timed out|timeout)\\b',
  'gi',
);

export interface Hit {
  from: number; // index in the text
  length: number;
  kind: 0 | 1 | 2; // address, error, warning
}

export function findHits(text: string): Hit[] {
  const out: Hit[] = [];
  for (const m of text.matchAll(WORDS)) out.push({ from: m.index, length: m[0].length, kind: m[1] ? 0 : m[2] ? 1 : 2 });
  return out;
}

interface Row {
  marker: IMarker;
  text: string;
  marks: IDecoration[];
}

const PAUSE = 100; // ms between passes, so that floods of output stay cheap

export class Highlighter {
  private rows: Row[] = [];
  private timer = 0;
  private subs: { dispose(): void }[];
  private colors: string[] = [];
  private on = true;

  constructor(
    private term: Terminal,
    theme: TermTheme,
  ) {
    this.setTheme(theme);
    const later = () => this.later();
    this.subs = [term.onWriteParsed(later), term.onScroll(later), term.onResize(later), term.buffer.onBufferChange(later)];
    // onScroll does not report the user's own scrolling
    term.element?.addEventListener('wheel', later, { passive: true });
    term.element?.addEventListener('keyup', later);
  }

  setTheme(t: TermTheme) {
    this.colors = [t.normal[5], t.normal[1], t.normal[3]];
    this.clear();
    this.later();
  }

  enable(on: boolean) {
    this.on = on;
    this.clear();
    this.later();
  }

  dispose() {
    clearTimeout(this.timer);
    for (const s of this.subs) s.dispose();
    this.clear();
  }

  private clear() {
    for (const r of this.rows) drop(r);
    this.rows = [];
  }

  private later() {
    if (!this.timer && this.on) this.timer = window.setTimeout(() => this.pass(), PAUSE);
  }

  private pass() {
    this.timer = 0;
    const b = this.term.buffer.active;
    if (b.type !== 'normal') return; // vim, htop and the like colour themselves
    const old = new Map(this.rows.map((r) => [r.marker.line, r]));
    const rows: Row[] = [];
    const cursor = b.baseY + b.cursorY;
    for (let y = b.viewportY; y < b.viewportY + this.term.rows; y++) {
      const line = b.getLine(y);
      const text = line?.translateToString(true) ?? '';
      const r = old.get(y);
      if (r && r.text === text) {
        old.delete(y);
        rows.push(r);
        continue;
      }
      const hits = line && text ? findHits(text) : [];
      if (!line || !hits.length) continue;
      const marker = this.term.registerMarker(y - cursor);
      if (!marker) continue;
      rows.push({ marker, text, marks: this.mark(line, marker, hits) });
    }
    for (const r of old.values()) drop(r);
    this.rows = rows;
  }

  private mark(line: IBufferLine, marker: IMarker, hits: Hit[]): IDecoration[] {
    // A wide character takes two cells but one place in the text.
    const at: number[] = [];
    for (let x = 0; x < line.length; x++) {
      const c = line.getCell(x);
      if (c && c.getWidth() > 0) for (let i = 0; i < (c.getChars().length || 1); i++) at.push(x);
    }
    const out: IDecoration[] = [];
    for (const h of hits) {
      const x = at[h.from];
      const end = at[h.from + h.length - 1];
      // The program has chosen a colour here: leave it.
      if (x === undefined || end === undefined || !line.getCell(x)?.isFgDefault()) continue;
      const d = this.term.registerDecoration({ marker, x, width: end - x + 1, foregroundColor: this.colors[h.kind] });
      if (d) out.push(d);
    }
    return out;
  }
}

function drop(r: Row) {
  for (const d of r.marks) d.dispose();
  r.marker.dispose();
}
