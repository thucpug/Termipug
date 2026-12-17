// xterm.js wrapper. Loaded with dynamic import so xterm and its CSS stay out of the main bundle.

import { FitAddon } from '@xterm/addon-fit';
import { SearchAddon } from '@xterm/addon-search';
import { Terminal, type ITheme } from '@xterm/xterm';
import '@xterm/xterm/css/xterm.css';
import { Highlighter } from './highlight';
import { LineTracker, type TrackerOptions } from './lineTracker';
import type { TermTheme } from './themes';

const NAMES = ['black', 'red', 'green', 'yellow', 'blue', 'magenta', 'cyan', 'white'] as const;

function xtermTheme(t: TermTheme): ITheme {
  const out: ITheme = {
    background: t.background,
    foreground: t.foreground,
    cursor: t.cursor,
    cursorAccent: t.background,
    selectionBackground: t.selection,
    selectionInactiveBackground: t.selection + 'AA',
  };
  NAMES.forEach((n, i) => {
    out[n] = t.normal[i];
    out[`bright${n[0].toUpperCase()}${n.slice(1)}` as 'brightBlack'] = t.bright[i];
  });
  return out;
}

export interface TermOptions {
  theme: TermTheme;
  fontFamily: string;
  fontSize: number;
  /** typed: by the user, not an answer of the terminal to the program in it. */
  onData(s: string, typed: boolean): void;
  onBinary(s: string): void;
  onResize(cols: number, rows: number): void;
  /** Return true when the app handled the key; xterm then ignores it. */
  onKey(e: KeyboardEvent): boolean;
  onSelection(text: string): void;
}

export class TermView {
  readonly term: Terminal;
  private fitter = new FitAddon();
  private searcher = new SearchAddon();
  private subs: { dispose(): void }[] = [];
  private marks: Highlighter;
  private tells = false; // xterm says what is user input
  private typed = true;

  constructor(el: HTMLElement, o: TermOptions) {
    this.term = new Terminal({
      fontFamily: `'${o.fontFamily}', 'Cascadia Mono', Consolas, 'Courier New', monospace`,
      fontSize: o.fontSize,
      lineHeight: 1.2,
      theme: xtermTheme(o.theme),
      cursorBlink: !matchMedia('(prefers-reduced-motion: reduce)').matches,
      scrollback: 5000,
      allowProposedApi: true,
      macOptionIsMeta: false,
      rightClickSelectsWord: false,
    });
    this.term.loadAddon(this.fitter);
    this.term.loadAddon(this.searcher);
    this.term.open(el);
    this.marks = new Highlighter(this.term, o.theme);
    this.subs.push(this.marks);
    // Not in the public API: it fires right before onData, for user input only.
    const core = (this.term as unknown as { _core?: { coreService?: { onUserInput?: (f: () => void) => { dispose(): void } } } })._core?.coreService;
    if (core?.onUserInput) {
      this.tells = true;
      this.typed = false;
      this.subs.push(core.onUserInput(() => (this.typed = true)));
    }
    // The app shortcuts must win before xterm turns keys into input. Composition
    // events (IME such as Unikey) are never touched here.
    this.term.attachCustomKeyEventHandler((e) => {
      if (e.isComposing || e.keyCode === 229) return true;
      if (e.type !== 'keydown') return true;
      return !o.onKey(e);
    });
    this.subs.push(
      this.term.onData((s) => {
        const typed = this.typed;
        this.typed = !this.tells;
        o.onData(s, typed && !/^\x1b\[[<M]/.test(s)); // a click belongs to one screen
      }),
      this.term.onBinary(o.onBinary),
      this.term.onResize(({ cols, rows }) => o.onResize(cols, rows)),
      this.term.onSelectionChange(() => {
        const s = this.term.getSelection();
        if (s) o.onSelection(s);
      }),
    );
  }

  get cols() {
    return this.term.cols;
  }
  get rows() {
    return this.term.rows;
  }

  write(b: Uint8Array, done: () => void) {
    this.term.write(b, done);
  }

  /** Fits to the container. Returns false when the container has no size (hidden). */
  fit(): boolean {
    const el = this.term.element?.parentElement;
    if (!el || el.clientWidth === 0 || el.clientHeight === 0) return false;
    this.fitter.fit();
    return true;
  }

  setFont(family: string, size: number) {
    this.term.options.fontFamily = `'${family}', 'Cascadia Mono', Consolas, 'Courier New', monospace`;
    this.term.options.fontSize = size;
  }

  /** Not inside a full-screen program such as vim. */
  atShell() {
    return this.term.buffer.active.type === 'normal';
  }

  /** The arrow keys in the form that the program in the terminal has asked for. */
  arrowsAsWanted(s: string): string {
    return s.replace(/^\x1b[[O]([ABCDHF])$/, this.term.modes.applicationCursorKeysMode ? '\x1bO$1' : '\x1b[$1');
  }

  track(o: TrackerOptions): LineTracker {
    const t = new LineTracker(this.term, o);
    this.subs.push(t);
    return t;
  }

  /** Where the cursor is, in px from box, and the size of a cell; null when scrolled away from it. */
  cursorBox(box: HTMLElement) {
    const el = this.term.element?.querySelector('.xterm-screen');
    const b = this.term.buffer.active;
    if (!el || b.viewportY !== b.baseY) return null;
    const r = el.getBoundingClientRect();
    const o = box.getBoundingClientRect();
    const w = r.width / this.cols;
    const h = r.height / this.rows;
    return { x: r.left - o.left + b.cursorX * w, y: r.top - o.top + b.cursorY * h, w, h, room: this.cols - b.cursorX, below: o.bottom - r.top - (b.cursorY + 1) * h };
  }

  highlight(on: boolean) {
    this.marks.enable(on);
  }

  setTheme(t: TermTheme) {
    this.term.options.theme = xtermTheme(t);
    this.marks.setTheme(t);
  }

  /** Repaints everything; used when a hidden tab is shown again. */
  refresh() {
    this.term.refresh(0, this.term.rows - 1);
  }

  paste(text: string) {
    this.term.paste(text);
  }

  selection(): string {
    return this.term.getSelection();
  }

  focus() {
    this.term.focus();
  }

  find(q: string, back: boolean): boolean {
    if (!q) return false;
    return back ? this.searcher.findPrevious(q) : this.searcher.findNext(q);
  }

  clearFind() {
    this.searcher.clearDecorations();
    this.term.clearSelection();
  }

  dispose() {
    for (const s of this.subs) s.dispose();
    this.term.dispose();
  }
}
