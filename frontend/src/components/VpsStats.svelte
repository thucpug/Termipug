<script lang="ts">
  // CPU, RAM and disk use of the VPS, in the footer of its terminal. Asks Go only
  // for the tab on screen while it is connected and the window is visible.
  import { api } from '../lib/api';
  import { locale, t } from '../lib/i18n.svelte';
  import { app, type Tab } from '../lib/state.svelte';
  import { fmtBytes } from '../lib/text';
  import type { VpsDisk, VpsStats } from '../lib/types';

  let { tab }: { tab: Tab } = $props();

  const EVERY = 5000;
  const FIRST = 1000; // a second reading soon, so that CPU shows up quickly

  let stats = $state<VpsStats | null>(null);
  let cpus = $state<number[]>([]); // the last three known CPU readings
  let readings = $state(0);
  let gone = $state(false); // this connection cannot give the numbers
  let hidden = $state(document.hidden);
  let fails = 0;
  let inflight: Promise<unknown> | null = null;

  $effect(() => {
    const f = () => (hidden = document.hidden);
    document.addEventListener('visibilitychange', f);
    return () => document.removeEventListener('visibilitychange', f);
  });

  // a new connection starts from nothing
  let conn = '';
  $effect(() => {
    const key = tab.state === 'open' ? `${tab.sid}@${tab.startedAt}` : '';
    if (key === conn) return;
    conn = key;
    stats = null;
    cpus = [];
    readings = 0;
    gone = false;
    fails = 0;
  });

  const on = $derived(!app.settings?.noStats);
  const asking = $derived(on && !gone && !hidden && tab.state === 'open' && !!tab.sid && app.active === tab.key);

  $effect(() => {
    if (!asking) return;
    const sid = tab.sid;
    let stopped = false;
    let timer = 0;
    const ask = async (first: boolean) => {
      while (inflight) await inflight; // one call at a time, also across a pause
      if (stopped) return;
      const call = api.SessionStats(sid);
      inflight = call.catch(() => {});
      try {
        const s = await call;
        if (stopped) return;
        fails = 0;
        if (!s.ok) {
          gone = true;
          stats = null;
          return;
        }
        stats = s;
        readings++;
        if (s.cpu >= 0) cpus = [...cpus.slice(-2), s.cpu];
      } catch {
        if (stopped) return;
        if (++fails >= 3) {
          gone = true;
          return;
        }
      } finally {
        inflight = null;
      }
      timer = window.setTimeout(() => void ask(false), first ? FIRST : EVERY);
    };
    void ask(true);
    return () => {
      stopped = true;
      clearTimeout(timer);
    };
  });

  const pct = (part: number, whole: number, up = false) => {
    if (!(whole > 0) || !(part >= 0)) return 0;
    const p = (part / whole) * 100;
    return Math.min(100, up ? Math.ceil(p) : Math.round(p));
  };
  const diskPct = (d: VpsDisk) => pct(d.used, d.total, true); // as df rounds
  const level = (p: number) => (p >= 90 ? 'danger' : p >= 80 ? 'warn' : '');

  // CPU only counts as high when it stays so for three readings in a row
  const cpuLevel = $derived(cpus.length >= 3 ? level(Math.min(...cpus)) : '');
  const cpu = $derived(cpus.length ? Math.round(cpus[cpus.length - 1]) : -1);
  const ram = $derived(stats && stats.memTotal > 0 ? pct(stats.memUsed, stats.memTotal) : -1);
  // "/" unless another disk is nearly full
  const disk = $derived.by(() => {
    const list = stats?.disks ?? [];
    let pick = list[0];
    for (const d of list) if (diskPct(d) >= 90 && diskPct(d) > diskPct(pick)) pick = d;
    return pick ?? null;
  });
  // which to hide first when the window is narrow: calm before high, then disk, RAM, CPU
  const rank = $derived.by(() => {
    const sev = (l: string) => (l === 'danger' ? 2 : l === 'warn' ? 1 : 0);
    const items = [
      { k: 'cpu', sev: cpu >= 0 ? sev(cpuLevel) : -1 },
      { k: 'ram', sev: ram >= 0 ? sev(level(ram)) : -1 },
      { k: 'disk', sev: disk ? sev(level(diskPct(disk))) : -1 },
    ].filter((x) => x.sev >= 0);
    items.sort((a, b) => b.sev - a.sev); // stable: CPU, RAM, disk among equals
    return Object.fromEntries(items.map((x, i) => [x.k, `r${i + 1}`])) as Record<string, string>;
  });
  // the first reading has no CPU yet; wait for the second so nothing jumps in
  const ready = $derived(!!stats && (cpu >= 0 || readings >= 2) && (cpu >= 0 || ram >= 0 || !!disk));

  const num = (n: number, digits = 2) => n.toLocaleString(locale(), { maximumFractionDigits: digits });
  const cpuTip = $derived(
    stats ? [t('Tải trung bình 1 phút: {0}', num(stats.load1)), ...(stats.cores > 0 ? [t('{0} nhân CPU', stats.cores)] : [])].join('\n') : '',
  );
  const ramTip = $derived(
    stats
      ? [
          t('RAM đã dùng {0} / {1}', fmtBytes(stats.memUsed), fmtBytes(stats.memTotal)),
          stats.swapTotal > 0 ? t('Swap đã dùng {0} / {1}', fmtBytes(stats.swapUsed), fmtBytes(stats.swapTotal)) : t('Không có swap'),
        ].join('\n')
      : '',
  );
  const diskTip = $derived(
    (stats?.disks ?? []).map((d) => `${d.mount}  ${fmtBytes(d.used)} / ${fmtBytes(d.total)} (${diskPct(d)}%)`).join('\n'),
  );
</script>

{#if on && ready && stats}
  <span class="stats">
    {#if cpu >= 0}
      <span class="it {cpuLevel} {rank.cpu}" title={cpuTip}>CPU <span class="v">{cpu}%</span></span>
    {/if}
    {#if ram >= 0}
      <span class="it {level(ram)} {rank.ram}" title={ramTip}>RAM <span class="v">{ram}%</span></span>
    {/if}
    {#if disk}
      {@const p = diskPct(disk)}
      <span class="it {level(p)} {rank.disk}" title={diskTip}>
        {#if disk.mount === '/'}{t('Ổ đĩa')}{:else}<span class="mnt">{t('Ổ {0}', disk.mount)}</span>{/if}
        <span class="v">{p}%</span>
      </span>
    {/if}
  </span>
{/if}

<style>
  .stats { display: flex; align-items: center; gap: 16px; min-width: 0; white-space: nowrap; }
  .it { display: inline-flex; align-items: baseline; gap: 5px; min-width: 0; cursor: default; }
  .v { display: inline-block; min-width: 4.6ch; font-variant-numeric: tabular-nums; }
  .mnt { max-width: 12ch; overflow: hidden; text-overflow: ellipsis; }
  .warn { color: var(--accent); }
  .danger { color: var(--danger); font-weight: 700; }

  /* Narrow windows: the footer keeps the lines it has without the numbers. It
     is one line from about 1015px (1050px in English); below that the left part
     has a line to itself. The widths hold for both languages. */
  @media (max-width: 1364px) {
    .r3 { display: none; }
    .mnt { max-width: 9ch; }
  }
  @media (max-width: 1264px) {
    .r2 { display: none; }
  }
  @media (min-width: 1015px) and (max-width: 1194px) {
    .stats { display: none; }
  }
  @media (max-width: 1014px) {
    .r2 { display: inline-flex; }
  }
</style>
