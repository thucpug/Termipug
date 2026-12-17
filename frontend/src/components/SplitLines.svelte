<script lang="ts">
  import { t } from '../lib/i18n.svelte';
  import type { Split } from '../lib/split.svelte';

  // The dividers between the panes: drag them, or use the arrow keys.
  let { split }: { split: Split } = $props();

  let box: HTMLDivElement;
  let held = $state('');

  function move(e: PointerEvent, id: 'x' | 'left' | 'right') {
    if (held !== id) return;
    const r = box.getBoundingClientRect();
    split.moveLine(id, id === 'x' ? ((e.clientX - r.left) / r.width) * 100 : ((e.clientY - r.top) / r.height) * 100);
  }

  function key(e: KeyboardEvent, id: 'x' | 'left' | 'right') {
    const d = { ArrowLeft: -2, ArrowUp: -2, ArrowRight: 2, ArrowDown: 2 }[e.key];
    if (!d || e.altKey) return;
    e.preventDefault();
    split.moveLine(id, split[id] + d);
  }
</script>

<div class="lines" bind:this={box}>
  {#each split.lines as line (line.id)}
    <!-- A separator with a value is a control. -->
    <!-- svelte-ignore a11y_no_noninteractive_tabindex, a11y_no_noninteractive_element_interactions -->
    <div
      class="line"
      class:v={line.id === 'x'}
      class:held={held === line.id}
      role="separator"
      tabindex="0"
      aria-orientation={line.id === 'x' ? 'vertical' : 'horizontal'}
      aria-label={t('Kéo để đổi cỡ các ô')}
      aria-valuenow={Math.round(split[line.id])}
      style:left="{line.at.l}%"
      style:top="{line.at.t}%"
      style:width={line.id === 'x' ? undefined : `${line.at.w}%`}
      style:height={line.id === 'x' ? '100%' : undefined}
      onpointerdown={(e) => {
        e.preventDefault(); // the terminal keeps the focus
        held = line.id;
        e.currentTarget.setPointerCapture(e.pointerId);
      }}
      onpointermove={(e) => move(e, line.id)}
      onpointerup={() => (held = '')}
      onpointercancel={() => (held = '')}
      ondblclick={() => split.moveLine(line.id, 50)}
      onkeydown={(e) => key(e, line.id)}
    ></div>
  {/each}
</div>

<style>
  .lines { position: absolute; inset: 0 0 var(--foot) 0; pointer-events: none; }
  .line { position: absolute; z-index: 10; pointer-events: auto; touch-action: none; height: 9px; margin-top: -4px; cursor: row-resize; }
  .line.v { width: 9px; margin: 0 0 0 -4px; cursor: col-resize; }
  .line::after { content: ''; position: absolute; left: 0; right: 0; top: 4px; height: 1px; background: var(--line-mid); }
  .line.v::after { top: 0; bottom: 0; left: 4px; right: auto; width: 1px; height: auto; }
  .line:hover::after, .line.held::after, .line:focus-visible::after { background: var(--accent); box-shadow: 0 0 0 1px var(--accent); }
  .line:focus-visible { outline: none; }
</style>
