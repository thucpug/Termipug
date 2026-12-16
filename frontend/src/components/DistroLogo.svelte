<script lang="ts">
  import { distro } from '../lib/distro';

  // tile: white logo on the distro colour (cards). Otherwise: coloured logo (tabs).
  let { os, size = 44, tile = true }: { os: string; size?: number; tile?: boolean } = $props();
  const d = $derived(distro(os));
  const icon = $derived(tile ? Math.round(size * 0.57) : size);
</script>

{#if tile}
  <span class="tile" style:width="{size}px" style:height="{size}px" style:background={d.bg}>
    <svg width={icon} height={icon} viewBox="0 0 24 24" fill="#FFFFFF" role="img" aria-label={d.name}><path d={d.path} /></svg>
  </span>
{:else}
  <svg width={size} height={size} viewBox="0 0 24 24" fill={d.tab} aria-hidden="true"><path d={d.path} /></svg>
{/if}

<style>
  .tile { flex: none; display: grid; place-items: center; border-radius: 10px; }
</style>
