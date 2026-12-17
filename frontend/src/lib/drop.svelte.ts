// Files dragged in from File Explorer. Only elements with [data-drop] take them;
// anywhere else the pointer shows that dropping does nothing.
//
// On Windows the paths come from the page: Wails hands the File objects of the
// drop event to Go, which answers with their absolute paths. So the webview must
// accept drops, and this page must stop it from opening what is dropped.

import { onFileDrop } from './api';

class Drag {
  /** data-drop value under the pointer while files are dragged, or ''. */
  over = $state('');
}
export const drag = new Drag();

const takers = new Map<string, (paths: string[]) => void>();

/** Hands files dropped on [data-drop=key] to take. Returns the function that stops it. */
export function takeDrops(key: string, take: (paths: string[]) => void): () => void {
  takers.set(key, take);
  return () => void takers.delete(key);
}

/** The same for files that were chosen in a dialog. */
export function give(key: string, paths: string[]) {
  if (paths.length) takers.get(key)?.(paths);
}

const hasFiles = (e: DragEvent) => !!e.dataTransfer?.types.includes('Files');

/** Without this the webview opens a dropped file or link in place of the app. Call first. */
export function guardDrops() {
  const guard = (e: DragEvent) => {
    const text = (e.target as Element | null)?.closest?.('input, textarea');
    if (text && !hasFiles(e)) return; // dragging text into a field is fine
    e.preventDefault();
    if (e.dataTransfer) e.dataTransfer.dropEffect = 'none';
  };
  window.addEventListener('dragover', guard);
  window.addEventListener('drop', guard);
}

function zone(e: DragEvent): string {
  const el = e.target as Element | null;
  if (!el?.closest || el.closest('dialog')) return '';
  return el.closest<HTMLElement>('[data-drop]')?.dataset.drop ?? '';
}

/** Starts listening. Call once the backend is ready. */
export function listenDrops() {
  let target = '';
  let timer = 0;
  // Registers its own listeners, so it has to come before ours: its dragover
  // allows a drop everywhere, and ours has the last word.
  onFileDrop((paths) => {
    const take = takers.get(target);
    target = '';
    if (paths.length) take?.(paths);
  });
  window.addEventListener('dragover', (e) => {
    if (!hasFiles(e)) return;
    drag.over = zone(e);
    e.dataTransfer!.dropEffect = drag.over ? 'copy' : 'none';
    clearTimeout(timer); // dragover repeats while files are held over the window
    timer = window.setTimeout(() => (drag.over = ''), 1000);
  });
  window.addEventListener('dragleave', (e) => {
    if (!e.relatedTarget) drag.over = ''; // left the window
  });
  window.addEventListener('drop', (e) => {
    if (!hasFiles(e)) return;
    target = zone(e); // the paths follow in a moment
    drag.over = '';
  });
}
