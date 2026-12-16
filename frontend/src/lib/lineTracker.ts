// Works out what is being typed at a shell prompt, by reading it off the screen.
//
// The shell on the server owns the line: Tab completes it, the arrow keys bring
// back old commands. So the screen is the truth, and local knowledge only covers
// keys whose echo is still on its way. Reading the screen also means that input
// the server does not echo, such as a password, is never seen here.

import type { IBufferLine, IMarker, Terminal } from '@xterm/xterm';

interface Start {
  marker: IMarker;
  col: number;
}

/** What ends a shell prompt: root@vps:~# , $ , % and the common fancy arrows. */
const PROMPT = /[#$%❯➜»]\s?$/;
const PRINTABLE = /^[^\x00-\x1f\x7f]+$/;

export interface TrackerOptions {
  /** line is null when unknown; drawn says that the screen shows exactly that line, cursor at its end. */
  onChange(line: string | null, drawn: boolean): void;
  onCommand(cmd: string): void;
  latency(): number;
}

export class LineTracker {
  /** The line as it will be once every key sent so far has been echoed. */
  line: string | null = null;
  private start: Start | null = null;
  private sent: Start[] = [];
  private searching = false; // Ctrl+R: the prompt is not a normal line
  private lastIn = 0;
  private timer = 0;
  private sub: { dispose(): void };

  constructor(
    private term: Terminal,
    private o: TrackerOptions,
  ) {
    this.sub = term.onWriteParsed(() => this.read());
  }

  dispose() {
    clearTimeout(this.timer);
    this.sub.dispose();
    this.reset();
    for (const s of this.sent) s.marker.dispose();
  }

  /** Called with everything the user sends, before it goes out. */
  input(s: string) {
    if (this.term.buffer.active.type !== 'normal') return this.reset(); // vim, htop, less
    if (s === '\r') {
      if (this.start) this.sent.push(this.start);
      this.start = null;
      this.searching = false;
      this.setLine(null);
      return;
    }
    if (s === '\x12') {
      this.reset();
      this.searching = true;
      return;
    }
    if (/[\r\n\x03\x04\x1a\x0c]/.test(s)) {
      this.reset();
      this.searching = false;
      return;
    }
    if (this.searching) return;
    if (!this.start) {
      const b = this.term.buffer.active;
      const before = b.getLine(b.baseY + b.cursorY)?.translateToString(false, 0, b.cursorX) ?? '';
      if (!PROMPT.test(before)) return;
      const marker = this.term.registerMarker(0);
      if (!marker) return;
      this.start = { marker, col: b.cursorX };
      this.line = '';
    }
    this.lastIn = Date.now();
    if (PRINTABLE.test(s)) this.setLine(this.line === null ? null : this.line + s);
    else if (s === '\x7f') this.setLine(this.line === null ? null : [...this.line].slice(0, -1).join(''));
    else this.setLine(null); // Tab, arrows, Ctrl+U...: wait and read the result
    this.later();
  }

  /** Reports the current line again. */
  refresh() {
    this.read();
  }

  reset() {
    this.start?.marker.dispose();
    this.start = null;
    this.setLine(null);
  }

  private setLine(l: string | null) {
    this.line = l;
    this.o.onChange(l, false);
  }

  /** Long enough after the last key for its echo to have arrived. */
  private quiet() {
    return Math.max(80, this.o.latency() * 1.5 + 40);
  }

  private later() {
    clearTimeout(this.timer);
    this.timer = window.setTimeout(() => this.read(), this.quiet() + 5);
  }

  private read() {
    this.finish();
    if (!this.start) return;
    const on = this.onScreen();
    if (on !== this.line && Date.now() - this.lastIn >= this.quiet()) this.line = on;
    this.o.onChange(this.line, this.line !== null && on === this.line);
  }

  /** The text from the prompt to the cursor; null when the cursor is not at its end. */
  private onScreen(): string | null {
    const b = this.term.buffer.active;
    if (!this.start || b.type !== 'normal') return null;
    const first = this.start.marker.line;
    const last = b.baseY + b.cursorY;
    if (first < 0 || last < first) return null;
    let text = '';
    for (let y = first; y <= last; y++) {
      const l = b.getLine(y);
      if (!l || (y > first && !l.isWrapped)) return null;
      text += l.translateToString(false, y === first ? this.start.col : 0, y === last ? b.cursorX : undefined);
      if (y === last && (l.translateToString(true, b.cursorX) || b.getLine(y + 1)?.isWrapped)) return null;
    }
    return text;
  }

  /** Reads commands whose Enter has been handled: the cursor has left their line. */
  private finish() {
    if (!this.sent.length) return;
    const b = this.term.buffer.active;
    if (b.type !== 'normal') return; // read them when vim and the like are closed
    const cursor = b.baseY + b.cursorY;
    this.sent = this.sent.filter((s) => {
      let y = s.marker.line;
      if (y < 0) return false; // cleared or scrolled out
      if (cursor <= y) return true;
      let l: IBufferLine | undefined = b.getLine(y);
      let text = l?.translateToString(!b.getLine(y + 1)?.isWrapped, s.col) ?? '';
      while ((l = b.getLine(++y))?.isWrapped) {
        if (y === cursor) return true;
        text += l.translateToString(!b.getLine(y + 1)?.isWrapped);
      }
      s.marker.dispose();
      if (text.trim().length > 1 && !text.startsWith(' ')) this.o.onCommand(text.trimEnd());
      return false;
    });
  }
}
