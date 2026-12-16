// xterm.js wrapper. Loaded with dynamic import so xterm and its CSS stay out of the main bundle.

import { FitAddon } from '@xterm/addon-fit';
import { SearchAddon } from '@xterm/addon-search';
import { Terminal, type ITheme } from '@xterm/xterm';
import '@xterm/xterm/css/xterm.css';

/** Colours from the design's Terminal screen (see docs/design.md). */
export const THEME: ITheme = {
  background: '#17181C',
  foreground: '#E4E3DF',
  cursor: '#E8B97A',
  cursorAccent: '#17181C',
  selectionBackground: '#4A4E58',
  selectionInactiveBackground: '#34373F',
  black: '#2B2E35',
  red: '#F2A184',
  green: '#A9CF8B',
  yellow: '#E8B97A',
  blue: '#8FB4E8',
  magenta: '#D6A6E0',
  cyan: '#7CC4D8',
  white: '#E4E3DF',
  brightBlack: '#7A7F8B',
  brightRed: '#F7BBA5',
  brightGreen: '#C2E2A8',
  brightYellow: '#F3CF9C',
  brightBlue: '#B1CDF2',
  brightMagenta: '#E6C2EC',
  brightCyan: '#A3DCEA',
  brightWhite: '#F0EFEC',
};

export interface TermOptions {
  fontFamily: string;
  fontSize: number;
  onData(s: string): void;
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

  constructor(el: HTMLElement, o: TermOptions) {
    this.term = new Terminal({
      fontFamily: `'${o.fontFamily}', 'Cascadia Mono', Consolas, 'Courier New', monospace`,
      fontSize: o.fontSize,
      lineHeight: 1.2,
      theme: THEME,
      cursorBlink: !matchMedia('(prefers-reduced-motion: reduce)').matches,
      scrollback: 5000,
      allowProposedApi: true,
      macOptionIsMeta: false,
      rightClickSelectsWord: false,
    });
    this.term.loadAddon(this.fitter);
    this.term.loadAddon(this.searcher);
    this.term.open(el);
    // The app shortcuts must win before xterm turns keys into input. Composition
    // events (IME such as Unikey) are never touched here.
    this.term.attachCustomKeyEventHandler((e) => {
      if (e.isComposing || e.keyCode === 229) return true;
      if (e.type !== 'keydown') return true;
      return !o.onKey(e);
    });
    this.subs.push(
      this.term.onData(o.onData),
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
