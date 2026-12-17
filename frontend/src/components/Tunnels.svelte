<script lang="ts">
  // The Tunnel button in the footer of a terminal and its popover: ports of this
  // computer that lead to services inside the VPS.
  import { tick } from 'svelte';
  import { api, copyText, errText, on } from '../lib/api';
  import { t } from '../lib/i18n.svelte';
  import { app, toast, type Tab } from '../lib/state.svelte';
  import type { TunnelView } from '../lib/types';
  import Confirm from './Confirm.svelte';
  import Icon from './Icon.svelte';

  let { tab, onclose }: { tab: Tab; onclose: () => void } = $props();

  const LOCAL = '127.0.0.1';
  const PRESETS = [
    { name: 'MySQL', local: 13306, port: 3306 },
    { name: 'PostgreSQL', local: 15432, port: 5432 },
    { name: 'Redis', local: 16379, port: 6379 },
  ];

  let open = $state(false);
  let box = $state<HTMLDivElement>();
  let list = $state.raw<TunnelView[] | null>(null);
  let busy = $state(''); // id of the tunnel being turned on or off
  let errors = $state<Record<string, string>>({}); // by id: why it could not be turned on
  let removing = $state.raw<TunnelView | null>(null);

  let form = $state<{ id: string; local: string; host: string; port: string } | null>(null);
  let formErr = $state('');
  let saving = $state(false);
  let first = $state<HTMLInputElement>();

  const running = $derived((list ?? []).filter((x) => x.running).length);

  $effect(() =>
    on('tunnel:state', (e) => {
      if (e.sid === tab.sid) list = (list ?? []).map((x) => (x.id === e.id ? e : x));
    }),
  );

  // Another tab of the same VPS may have changed the list meanwhile.
  $effect(() => {
    if (tab.sid && app.active === tab.key) void load();
  });

  async function load() {
    try {
      list = (await api.Tunnels(tab.sid)) ?? [];
    } catch (e) {
      if (open) toast(errText(e));
    }
  }

  // The footer wraps in a narrow window, so the button can be anywhere in it.
  let left = $state(0);
  function place() {
    const at = box!.getBoundingClientRect().left;
    const width = Math.min(560, window.innerWidth - 40);
    left = Math.max(20, Math.min(at - 280, window.innerWidth - 20 - width)) - at;
  }

  async function toggle() {
    if (open) return close();
    errors = {};
    await load();
    place();
    open = true;
    if (!list?.length) add();
    else form = null;
  }

  function close() {
    open = false;
    form = null;
  }

  async function edit(v: TunnelView | null) {
    form = v ? { id: v.id, local: String(v.localPort), host: v.host, port: String(v.port) } : { id: '', local: '', host: LOCAL, port: '' };
    formErr = '';
    await tick();
    first?.focus();
  }
  const add = () => void edit(null);

  function preset(p: (typeof PRESETS)[number]) {
    if (!form) return;
    let local = p.local;
    while (list?.some((x) => x.localPort === local && x.id !== form?.id)) local++;
    form = { ...form, local: String(local), port: String(p.port) };
    formErr = '';
  }

  const portOf = (s: string) => (/^\d{1,5}$/.test(s.trim()) ? Number(s) : 0); // Go explains a 0

  async function save(e: SubmitEvent) {
    e.preventDefault();
    if (!form || saving) return;
    saving = true;
    formErr = '';
    try {
      const v = await api.SaveTunnel(tab.sid, { id: form.id, localPort: portOf(form.local), host: form.host, port: portOf(form.port) });
      delete errors[v.id];
      form = null;
      await load();
    } catch (err) {
      formErr = errText(err);
    } finally {
      saving = false;
    }
  }

  async function turn(v: TunnelView) {
    busy = v.id;
    delete errors[v.id];
    try {
      await (v.running ? api.StopTunnel(tab.sid, v.id) : api.StartTunnel(tab.sid, v.id));
    } catch (e) {
      errors[v.id] = errText(e);
    } finally {
      busy = '';
    }
  }

  const addr = (host: string, port: number) => (host.includes(':') ? `[${host}]:${port}` : `${host}:${port}`);

  async function copy(v: TunnelView) {
    const a = addr(LOCAL, v.localPort);
    await copyText(a);
    toast(() => t('Đã copy {0}.', a));
  }

  function outside(e: PointerEvent) {
    // The question before deleting is outside of it in the page, but part of it.
    if (open && !box?.contains(e.target as Node) && !document.querySelector('dialog[open]')) close();
  }

  function key(e: KeyboardEvent) {
    if (e.key !== 'Escape' || !open || app.active !== tab.key || document.querySelector('dialog[open]')) return;
    e.preventDefault();
    e.stopPropagation();
    close();
    onclose();
  }
</script>

<svelte:window onpointerdown={outside} onkeydowncapture={key} onresize={() => open && place()} />

<div class="wrap" bind:this={box}>
  <button class="ghost fb" class:on={running > 0} type="button" aria-expanded={open} title={running ? t('{0} tunnel đang chạy', running) : t('Mở cổng vào dịch vụ bên trong VPS, như MySQL')} onclick={toggle}>
    <svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M3 20v-7a9 9 0 0 1 18 0v7M8 20v-7a4 4 0 0 1 8 0v7M2 20h7M15 20h7" /></svg><span class="lb">Tunnel</span>{#if running}<span class="count">{running}</span>{/if}
  </button>
  {#if open}
    <div class="box" role="dialog" aria-label="Tunnel" tabindex="-1" style:left="{left}px">
      <div class="top">
        <p>{t('Nối phần mềm trên máy này (HeidiSQL, DBeaver...) vào dịch vụ chỉ mở bên trong VPS.')}</p>
        {#if !form}<button class="btn add" type="button" onclick={add}><Icon name="plus" size={14} width={2.4} />{t('Thêm tunnel')}</button>{/if}
      </div>

      {#if form}
        <form onsubmit={save} novalidate>
          <div class="presets" role="group" aria-label={t('Mẫu sẵn')}>
            {#each PRESETS as p (p.name)}<button class="chip" type="button" onclick={() => preset(p)}>{p.name}</button>{/each}
          </div>
          <div class="fields">
            <div class="field p"><label for="tn-local-{tab.key}">{t('Cổng máy này')}</label><input id="tn-local-{tab.key}" bind:this={first} class="input mono" bind:value={form.local} inputmode="numeric" maxlength="5" placeholder="13306" autocomplete="off" aria-describedby="tn-err-{tab.key}" /></div>
            <span class="arrow" aria-hidden="true">→</span>
            <div class="field h"><label for="tn-host-{tab.key}">{t('Địa chỉ trên VPS')}</label><input id="tn-host-{tab.key}" class="input mono" bind:value={form.host} placeholder={LOCAL} autocomplete="off" spellcheck="false" aria-describedby="tn-err-{tab.key}" /></div>
            <div class="field p"><label for="tn-port-{tab.key}">{t('Cổng trên VPS')}</label><input id="tn-port-{tab.key}" class="input mono" bind:value={form.port} inputmode="numeric" maxlength="5" placeholder="3306" autocomplete="off" aria-describedby="tn-err-{tab.key}" /></div>
          </div>
          <p class="err" id="tn-err-{tab.key}" role="alert">{formErr}</p>
          <div class="actions">
            <button class="btn primary" type="submit" disabled={saving}>{t('Lưu')}</button>
            {#if list?.length}<button class="btn" type="button" onclick={() => (form = null)} disabled={saving}>{t('Hủy')}</button>{/if}
          </div>
        </form>
      {:else if list?.length}
        <ul>
          {#each list as v (v.id)}
            {@const problem = errors[v.id] || v.message}
            <li>
              <div class="line">
                <span class="dot" class:run={v.running} class:bad={v.running && !!v.message}></span>
                <div class="what">
                  <span class="route">{t('Cổng máy này')} <b class="mono">{v.localPort}</b> <span aria-hidden="true">→</span> <span class="mono">{addr(v.host, v.port)}</span> {t('trên VPS')}</span>
                  <span class="state">{v.running ? t('Đang chạy') : t('Đang tắt')}
                    <button class="ghost act" type="button" aria-label={t('Sửa tunnel {0}', v.localPort)} onclick={() => void edit(v)}>{t('Sửa')}</button>
                    <button class="ghost act" type="button" aria-label={t('Xóa tunnel {0}', v.localPort)} onclick={() => (removing = v)}>{t('Xóa')}</button>
                  </span>
                </div>
                <button class="ghost cp" type="button" aria-label="Copy {addr(LOCAL, v.localPort)}" title="Copy {addr(LOCAL, v.localPort)}" onclick={() => copy(v)}><Icon name="copy" size={15} /></button>
                <button class="btn sw" type="button" aria-label={v.running ? t('Tắt tunnel {0}', v.localPort) : t('Bật tunnel {0}', v.localPort)} disabled={busy === v.id} onclick={() => turn(v)}>{v.running ? t('Tắt') : t('Bật')}</button>
              </div>
              {#if problem}<p class="err" role="alert">{problem}</p>{/if}
            </li>
          {/each}
        </ul>
        <p class="tip">{t('Trong phần mềm, nhập host 127.0.0.1 và cổng máy này. Cổng đóng khi bạn đóng tab.')}</p>
      {/if}
    </div>
  {/if}
</div>

{#if removing}
  {@const v = removing}
  <Confirm
    title={t('Xóa tunnel {0}?', v.localPort)}
    text={v.running ? t('Phần mềm đang nối qua cổng này sẽ mất kết nối.') : `${addr(LOCAL, v.localPort)} → ${addr(v.host, v.port)}`}
    action={t('Xóa tunnel')}
    run={async () => {
      await api.DeleteTunnel(tab.sid, v.id);
      await load();
    }}
    onclose={() => (removing = null)}
  />
{/if}

<style>
  .wrap { position: relative; }
  .fb { display: flex; align-items: center; gap: 7px; height: 34px; padding: 0 11px; }
  .fb.on { color: var(--ok); }
  .count { min-width: 18px; padding: 0 5px; border-radius: 9px; background: var(--ok); color: var(--on-accent); font-size: 12px; font-weight: 700; line-height: 18px; text-align: center; }
  .box {
    position: absolute; bottom: calc(100% + 10px); z-index: 20; width: min(560px, calc(100vw - 40px)); padding: 14px;
    display: flex; flex-direction: column; gap: 12px; color: var(--text);
    border-radius: var(--r-card); background: var(--bg-panel); border: 1px solid var(--line-mid); box-shadow: 0 10px 28px rgb(0 0 0 / 50%);
  }
  .top { display: flex; align-items: center; justify-content: space-between; gap: 12px; color: var(--text-3); line-height: 1.45; }
  .add { height: 38px; padding: 0 14px; gap: 7px; }
  form { display: flex; flex-direction: column; gap: 12px; padding: 12px; border-radius: var(--r-box); background: var(--bg-card); border: 1px solid var(--line); }
  .presets { display: flex; flex-wrap: wrap; gap: 6px; }
  .presets .chip { height: 30px; padding: 0 12px; font-size: 13px; }
  .fields { display: flex; align-items: flex-end; gap: 10px; }
  .p { flex: 0 0 112px; }
  .h { flex: 1; }
  .arrow { height: var(--h-ctl); line-height: var(--h-ctl); color: var(--text-4); }
  .actions { display: flex; gap: 10px; }
  .actions .btn { height: 38px; }
  ul { list-style: none; margin: 0; padding: 0; max-height: min(340px, calc(100vh - 280px)); overflow-y: auto; display: flex; flex-direction: column; gap: 4px; }
  li { padding: 6px 6px 6px 10px; border-radius: 9px; }
  li:hover, li:focus-within { background: var(--bg-nav-on); }
  .line { display: flex; align-items: center; gap: 8px; }
  .dot { flex: none; width: 8px; height: 8px; border-radius: 50%; background: var(--line-on); }
  .dot.run { background: var(--ok); }
  .dot.bad { background: var(--danger); }
  .what { flex: 1; min-width: 0; display: flex; flex-direction: column; gap: 1px; padding-left: 4px; }
  .route { overflow-wrap: anywhere; }
  .state { display: flex; align-items: center; gap: 2px; font-size: 12.5px; color: var(--text-4); }
  .cp { flex: none; display: grid; place-items: center; width: 32px; height: 32px; padding: 0; }
  .act { height: 24px; padding: 0 7px; text-decoration: underline; text-underline-offset: 2px; }
  .state .act:first-of-type { margin-left: 8px; }
  .sw { flex: none; min-width: 58px; height: 32px; padding: 0 12px; }
  li .err { padding: 4px 8px 2px 20px; }
  .tip { font-size: 12.5px; color: var(--text-4); }
</style>
