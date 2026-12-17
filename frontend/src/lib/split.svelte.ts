// Several terminals shown together in one tab. Each pane is an ordinary Tab; a
// Split only says which ones are together and where.

export const MAX_PANES = 4;
const MIN = 18; // percent of the width or height

/** In percent of the area. */
export interface Rect {
  l: number;
  t: number;
  w: number;
  h: number;
}

export class Split {
  /** Tab keys: left, top right, bottom right, bottom left. So adding one moves nobody to the other side. */
  panes = $state<string[]>([]);
  /** The pane that had the focus last. */
  last = $state('');
  /** Where the dividers are, in percent: between the columns, and in each of them. */
  x = $state(50);
  left = $state(50);
  right = $state(50);
  /** Keys typed in one pane go to all that take part. */
  together = $state(false);
  /** Panes that do not take part. */
  off = $state<string[]>([]);

  rect(key: string): Rect {
    const n = this.panes.length;
    const i = this.panes.indexOf(key);
    const onLeft = i === 0 || i === 3;
    const [l, w] = onLeft ? [0, this.x] : [this.x, 100 - this.x];
    const cut = onLeft ? (n > 3 ? this.left : 100) : n > 2 ? this.right : 100;
    return i < 2 ? { l, w, t: 0, h: cut } : { l, w, t: cut, h: 100 - cut };
  }

  /** The dividers that can be dragged. */
  get lines(): { id: 'x' | 'left' | 'right'; at: Rect }[] {
    const n = this.panes.length;
    const out: { id: 'x' | 'left' | 'right'; at: Rect }[] = [{ id: 'x', at: { l: this.x, t: 0, w: 0, h: 100 } }];
    if (n > 2) out.push({ id: 'right', at: { l: this.x, t: this.right, w: 100 - this.x, h: 0 } });
    if (n > 3) out.push({ id: 'left', at: { l: 0, t: this.left, w: this.x, h: 0 } });
    return out;
  }

  moveLine(id: 'x' | 'left' | 'right', to: number) {
    this[id] = Math.min(100 - MIN, Math.max(MIN, to));
  }

  /** The pane next to key in a direction, or undefined. */
  beside(key: string, dx: number, dy: number): string | undefined {
    const mid = (k: string) => {
      const r = this.rect(k);
      return { x: r.l + r.w / 2, y: r.t + r.h / 2 };
    };
    const from = mid(key);
    return this.panes
      .filter((k) => k !== key)
      .map((k) => ({ k, x: mid(k).x - from.x, y: mid(k).y - from.y }))
      .filter((p) => (dx ? p.x * dx > 1 : p.y * dy > 1 && Math.abs(p.x) < 1))
      .sort((a, b) => Math.abs(a.x) + Math.abs(a.y) - Math.abs(b.x) - Math.abs(b.y))[0]?.k;
  }

  takesPart(key: string): boolean {
    return this.together && !this.off.includes(key);
  }

  tick(key: string, on: boolean) {
    this.off = this.off.filter((k) => k !== key);
    if (!on) this.off.push(key);
  }
}
