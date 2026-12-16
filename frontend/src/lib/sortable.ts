import { flushSync } from 'svelte';

// Drag to reorder the [data-sort] children of a container. The order belongs to
// the caller: move(from, to) must change it, and the keyed list then moves the
// same elements. Elements inside [data-nodrag] never start a drag.

export interface SortOptions {
  move: (from: number, to: number) => void;
  /** A drag has begun on this item. */
  start?: (index: number) => void;
  /** Dropped in a new place. */
  drop?: () => void;
}

const THRESHOLD = 6; // px; less is a click

export function sortable(box: HTMLElement, options: SortOptions) {
  let opt = options;
  let press: { el: HTMLElement; id: number; x: number; y: number; left: number; top: number } | null = null;
  let dragging = false;
  let moved = false;

  const items = () => [...box.querySelectorAll<HTMLElement>('[data-sort]')];

  function down(e: PointerEvent) {
    const t = e.target as HTMLElement;
    const el = t.closest<HTMLElement>('[data-sort]');
    if (e.button !== 0 || !el || t.closest('[data-nodrag]') || items().length < 2) return;
    press = { el, id: e.pointerId, x: e.clientX, y: e.clientY, left: el.offsetLeft, top: el.offsetTop };
  }

  function onmove(e: PointerEvent) {
    if (!press || e.pointerId !== press.id) return;
    if (!dragging) {
      if (Math.hypot(e.clientX - press.x, e.clientY - press.y) < THRESHOLD) return;
      dragging = true;
      moved = false;
      box.setPointerCapture(press.id); // on the box: the item itself moves in the page
      press.el.classList.add('dragging');
      const i = items().indexOf(press.el);
      flushSync(() => opt.start?.(i));
    }
    const list = items();
    const from = list.indexOf(press.el);
    const to = list.findIndex((el, i) => {
      if (i === from) return false;
      const r = el.getBoundingClientRect();
      if (e.clientY < r.top || e.clientY > r.bottom) return false;
      const mid = r.left + r.width / 2;
      return i > from ? e.clientX > mid && e.clientX < r.right + 12 : e.clientX < mid && e.clientX > r.left - 12;
    });
    if (to >= 0) {
      flushSync(() => opt.move(from, to));
      moved = true;
    }
    // Follow the pointer from wherever the item sits now.
    const dx = e.clientX - press.x + press.left - press.el.offsetLeft;
    const dy = e.clientY - press.y + press.top - press.el.offsetTop;
    press.el.style.transform = `translate(${dx}px, ${box.dataset.axis === 'x' ? 0 : dy}px)`;
  }

  function up() {
    if (press && dragging) {
      press.el.classList.remove('dragging');
      press.el.style.transform = '';
    }
    const done = dragging && moved;
    press = null;
    dragging = moved = false;
    if (done) opt.drop?.();
  }

  box.addEventListener('pointerdown', down);
  box.addEventListener('pointermove', onmove);
  box.addEventListener('pointerup', up);
  box.addEventListener('pointercancel', up);
  box.addEventListener('lostpointercapture', up);
  return {
    update: (o: SortOptions) => (opt = o),
    destroy() {
      box.removeEventListener('pointerdown', down);
      box.removeEventListener('pointermove', onmove);
      box.removeEventListener('pointerup', up);
      box.removeEventListener('pointercancel', up);
      box.removeEventListener('lostpointercapture', up);
    },
  };
}
