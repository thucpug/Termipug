<script lang="ts">
  import { onMount } from 'svelte';
  import { api, errText } from '../lib/api';
  import { t } from '../lib/i18n.svelte';
  import { toast } from '../lib/state.svelte';
  import { fold } from '../lib/text';
  import type { CommandView } from '../lib/types';
  import CommandForm from './CommandForm.svelte';
  import Confirm from './Confirm.svelte';
  import Icon from './Icon.svelte';
  import Menu from './Menu.svelte';

  // The saved commands of one host, above the footer. A click on a name types
  // the command, ▶ runs it.
  let {
    hostId,
    title,
    targets = [title],
    last,
    onfill,
    onrun,
    onclose,
  }: { hostId: string; title: string; targets?: string[]; last: string; onfill: (text: string) => void; onrun: (text: string) => void; onclose: () => void } = $props();

  let list = $state.raw<CommandView[] | null>(null);
  let query = $state('');
  let form = $state.raw<{ command?: CommandView } | null>(null);
  let ask = $state.raw<{ title: string; text: string; action: string; run: () => Promise<unknown> } | null>(null);
  let search = $state<HTMLInputElement>();

  const shown = $derived.by(() => {
    const words = fold(query.trim()).split(/\s+/).filter(Boolean);
    return (list ?? []).filter((c) => words.every((w) => fold(`${c.name} ${c.text}`).includes(w)));
  });
  // The list comes in order: this host, its groups one after the other, all hosts.
  const sections = $derived.by(() => {
    const out: { key: string; scope: string; items: CommandView[] }[] = [];
    for (const c of shown) {
      const key = c.scope + c.groupId;
      if (out.at(-1)?.key !== key) out.push({ key, scope: c.scope, items: [] });
      out.at(-1)!.items.push(c);
    }
    return out;
  });

  onMount(() => {
    void load();
    search?.focus();
  });

  async function load() {
    try {
      list = (await api.Commands(hostId)) ?? [];
    } catch (e) {
      toast(errText(e));
      onclose();
    }
  }

  function heading(s: { scope: string; items: CommandView[] }): { name: string; note: string } {
    const c = s.items[0];
    if (s.scope === 'host') return { name: t('Chỉ VPS này'), note: '' };
    if (s.scope === 'all') return { name: t('Mọi VPS'), note: '' };
    return { name: t('Nhóm {0}', c.group), note: c.readOnly ? t('được chia sẻ cho bạn') : c.shared ? t('người nhận chia sẻ cũng thấy') : '' };
  }

  function run(c: CommandView) {
    if (!c.confirm) return onrun(c.text);
    const where = targets.length > 1 ? t('{0} VPS ({1})', targets.length, targets.join(', ')) : title;
    ask = { title: t('Chạy {0} trên {1}?', c.name, where), text: c.text, action: t('Chạy'), run: async () => onrun(c.text) };
  }

  function remove(c: CommandView) {
    ask = {
      title: t('Xóa lệnh {0}?', c.name),
      text: c.text,
      action: t('Xóa lệnh'),
      run: async () => {
        await api.DeleteCommand(c.id);
        await load();
      },
    };
  }
</script>

<section class="cmds" aria-label={t('Lệnh lưu sẵn')}>
  <div class="top">
    <input bind:this={search} class="input" bind:value={query} aria-label={t('Tìm lệnh')} placeholder={t('Tìm lệnh')} autocomplete="off" spellcheck="false" />
    <button class="btn save" type="button" onclick={() => (form = {})}><Icon name="plus" size={14} width={2.4} />{t('Lưu lệnh')}</button>
  </div>
  <div class="scroll">
    {#each sections as s (s.key)}
      {@const h = heading(s)}
      <h2>{h.name}{#if h.note}<span> · {h.note}</span>{/if}</h2>
      <ul>
        {#each s.items as c (c.id)}
          <li>
            <button class="fill" type="button" title={c.text} onclick={() => onfill(c.text)}>
              <span class="n">{c.name}{#if c.confirm}<span class="ask">{t('hỏi trước khi chạy')}</span>{/if}</span>
              <span class="c mono">{c.text.replace(/\s*\n\s*/g, ' ⏎ ')}</span>
            </button>
            {#if !c.readOnly}
              <div class="m"><Menu label={t('Sửa hoặc xóa lệnh {0}', c.name)} size={32} items={[{ label: t('Sửa'), run: () => (form = { command: c }) }, { label: t('Xóa'), danger: true, run: () => remove(c) }]} /></div>
            {/if}
            <button class="run" type="button" aria-label={t('Chạy {0}', c.name)} title={t('Chạy')} onclick={() => run(c)}>
              <svg width="13" height="13" viewBox="0 0 12 12" fill="currentColor" aria-hidden="true"><path d="M2.5 1.2 10.5 6l-8 4.8z" /></svg>
            </button>
          </li>
        {/each}
      </ul>
    {/each}
    {#if list && !shown.length}
      <p class="none">{list.length ? t('Không có lệnh nào khớp.') : t('Chưa có lệnh nào. Chạy một lệnh hay dùng rồi bấm Lưu lệnh.')}</p>
    {/if}
  </div>
  {#if shown.length}<p class="tip">{t('Bấm tên để điền vào dòng lệnh, bấm ▶ để chạy luôn.')}</p>{/if}
</section>

{#if form}
  <CommandForm
    {hostId}
    command={form.command}
    text={last}
    onclose={() => (form = null)}
    onsaved={() => {
      form = null;
      void load();
    }}
  />
{/if}
{#if ask}<Confirm {...ask} onclose={() => (ask = null)} />{/if}

<style>
  .cmds { display: flex; flex-direction: column; gap: 8px; }
  .top { display: flex; gap: 8px; padding: 0 4px 4px; }
  .top .input { flex: 1; min-width: 0; height: 38px; }
  .save { height: 38px; padding: 0 14px; gap: 7px; display: flex; align-items: center; white-space: nowrap; }
  .scroll { max-height: min(400px, calc(100vh - 260px)); overflow-y: auto; display: flex; flex-direction: column; gap: 6px; min-height: 60px; }
  h2 { padding: 4px 10px 0; font-size: 13px; font-weight: 600; color: var(--text-3); }
  h2 span { font-weight: 400; color: var(--text-4); }
  ul { list-style: none; margin: 0; padding: 0; }
  li { display: flex; align-items: center; gap: 4px; padding: 3px 6px 3px 0; border-radius: 9px; }
  li:hover, li:focus-within { background: var(--bg-nav-on); }
  .fill { flex: 1; min-width: 0; display: flex; flex-direction: column; gap: 2px; padding: 7px 10px; border: 0; border-radius: 8px; background: transparent; color: var(--text); text-align: left; }
  .n { font-weight: 600; }
  .ask { margin-left: 8px; font-size: 12px; font-weight: 400; color: var(--danger); }
  .c { font-size: 12.5px; color: var(--text-4); white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
  .m { opacity: 0; }
  li:hover .m, li:focus-within .m { opacity: 1; }
  .run { flex: none; display: grid; place-items: center; width: 36px; height: 32px; padding: 0; border: 1px solid var(--line-mid); border-radius: 8px; background: transparent; color: var(--text-2); }
  .run:hover, .run:focus-visible { background: var(--accent); border-color: var(--accent); color: var(--on-accent); }
  .none, .tip { padding: 4px 10px; color: var(--text-4); font-size: 13px; }
  .tip { font-size: 12.5px; }
</style>
