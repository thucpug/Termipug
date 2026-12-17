/** Attachment for a popup placed with `right`: moves it so that it does not leave the window. */
export function onScreen(el: HTMLElement) {
  const r = el.getBoundingClientRect();
  const over = r.left < 12 ? r.left - 12 : Math.max(0, r.right + 12 - document.documentElement.clientWidth);
  if (over) el.style.right = `${parseFloat(getComputedStyle(el).right) + over}px`;
}
