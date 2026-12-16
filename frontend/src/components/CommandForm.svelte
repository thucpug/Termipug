<script lang="ts">
  import { api, errText } from '../lib/api';
  import { t } from '../lib/i18n.svelte';
  import { app } from '../lib/state.svelte';
  import type { CommandScope, CommandView } from '../lib/types';
  import Dialog from './Dialog.svelte';

  // Saves a new command or changes one.
  let {
    hostId,
    command,
    text: initial = '',
    onsaved,
    onclose,
  }: { hostId: string; command?: CommandView; text?: string; onsaved: () => void; onclose: () => void } = $props();

  // svelte-ignore state_referenced_locally
  let name = $state(command?.name ?? '');
  // svelte-ignore state_referenced_locally
  let text = $state(command?.text ?? initial);
  // svelte-ignore state_referenced_locally
  let ask = $state(command?.confirm ?? false);
  // svelte-ignore state_referenced_locally
  let scope = $state<string>(command?.scope === 'group' ? `group:${command.groupId}` : (command?.scope ?? 'all'));
  let busy = $state(false);
  let error = $state('');

  // svelte-ignore state_referenced_locally
  const prefilled = !command && !!initial;
  const host = $derived(app.hostById(hostId));
  const groups = $derived(host && !host.readOnly ? app.groups.filter((g) => host.groupIds.includes(g.id)) : []);
  const group = $derived(groups.find((g) => scope === `group:${g.id}`));
  const scopes = $derived<{ id: string; text: string }[]>([
    { id: 'all', text: t('Mọi VPS') },
    ...groups.map((g) => ({ id: `group:${g.id}`, text: t('Nhóm {0}', g.name) })),
    ...(hostId ? [{ id: 'host', text: t('Chỉ VPS này') }] : []),
  ]);

  async function save(e: SubmitEvent) {
    e.preventDefault();
    if (!text.trim()) {
      error = t('Hãy nhập lệnh.');
      return;
    }
    busy = true;
    error = '';
    try {
      await api.SaveCommand({ id: command?.id ?? '', name, text, confirm: ask, scope: scope.split(':')[0] as CommandScope, groupId: scope.startsWith('group:') ? scope.slice(6) : '', hostId });
      onsaved();
    } catch (err) {
      error = errText(err);
    } finally {
      busy = false;
    }
  }
</script>

<Dialog title={command ? t('Sửa lệnh') : t('Lưu lệnh')} {onclose} width={480}>
  <form class="cf" onsubmit={save} novalidate>
    <div class="f">
      <label for="cf-name">{t('Tên')}</label>
      <!-- svelte-ignore a11y_autofocus -->
      <input id="cf-name" class="input" autofocus bind:value={name} placeholder={t('Ví dụ: Restart game')} maxlength="60" autocomplete="off" />
    </div>
    <div class="f">
      <label for="cf-text">{t('Lệnh')}</label>
      <textarea id="cf-text" class="input mono ta" rows="3" bind:value={text} spellcheck="false" aria-invalid={!!error} aria-describedby="cf-err"></textarea>
      {#if error}<span class="err" id="cf-err" role="alert">{error}</span>{:else if prefilled}<span class="hint">{t('Điền sẵn lệnh bạn vừa chạy.')}</span>{/if}
    </div>
    {#if scopes.length > 1}
      <div class="f">
        <span class="lab">{t('Dùng cho')}</span>
        {#if scopes.length > 3}
          <select class="input" aria-label={t('Dùng cho')} bind:value={scope}>{#each scopes as s (s.id)}<option value={s.id}>{s.text}</option>{/each}</select>
        {:else}
        <div class="seg" role="group" aria-label={t('Dùng cho')}>
          {#each scopes as s (s.id)}
            <button type="button" aria-pressed={scope === s.id} onclick={() => (scope = s.id)}>{s.text}</button>
          {/each}
        </div>
        {/if}
        {#if group?.shared}<span class="hint">{t('Nhóm này đang chia sẻ nên người nhận cũng dùng được lệnh.')}</span>{/if}
      </div>
    {/if}
    <label class="check" for="cf-ask">
      <input id="cf-ask" type="checkbox" bind:checked={ask} />
      <span>{t('Hỏi trước khi chạy')}<span class="hint">{t('Nên bật với lệnh restart, xóa hoặc cập nhật.')}</span></span>
    </label>
    <div class="actions">
      <button class="btn primary" type="submit" disabled={busy}>{t('Lưu')}</button>
      <button class="btn" type="button" onclick={onclose} disabled={busy}>{t('Hủy')}</button>
    </div>
  </form>
</Dialog>

<style>
  .cf { display: flex; flex-direction: column; gap: 15px; }
  .f { display: flex; flex-direction: column; gap: 6px; }
  .f label, .lab { font-size: 13px; color: var(--text-2); }
  .ta { height: auto; padding: 10px 12px; font-size: 13.5px; line-height: 1.5; resize: vertical; }
  .hint { display: block; font-size: 12.5px; color: var(--text-4); }
  .seg { display: flex; gap: 4px; padding: 4px; border-radius: var(--r-box); background: var(--bg); }
  .seg button { flex: 1; min-width: 0; height: 34px; padding: 0 8px; border: 0; border-radius: 7px; background: transparent; color: var(--text); font-size: 13px; font-weight: 600; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
  .seg button[aria-pressed='true'] { background: var(--bg-seg-on); }
  .actions { display: flex; gap: 10px; }
</style>
