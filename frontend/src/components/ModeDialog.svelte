<script lang="ts">
  import { errText } from '../lib/api';
  import { t } from '../lib/i18n.svelte';
  import type { RemoteEntry } from '../lib/types';
  import Dialog from './Dialog.svelte';

  // Permissions as boxes to tick and as the number people know them by.
  let { entries, run, onclose }: { entries: RemoteEntry[]; run: (perm: number, deep: boolean) => Promise<unknown>; onclose: () => void } = $props();

  // svelte-ignore state_referenced_locally
  let text = $state(entries[0].perm.toString(8).padStart(3, '0'));
  let deep = $state(false);
  let busy = $state(false);
  let error = $state('');

  const perm = $derived(/^[0-7]{3,4}$/.test(text.trim()) ? parseInt(text.trim(), 8) : -1);
  const dirs = $derived(entries.some((e) => e.kind === 'dir'));
  const WHO = $derived([
    { name: t('Chủ file'), shift: 6 },
    { name: t('Nhóm của file'), shift: 3 },
    { name: t('Người khác'), shift: 0 },
  ]);
  const WHAT = $derived([
    { name: t('Đọc'), bit: 4 },
    { name: t('Ghi'), bit: 2 },
    { name: t('Chạy'), bit: 1 },
  ]);

  function flip(mask: number) {
    text = ((perm < 0 ? 0 : perm) ^ mask).toString(8).padStart(3, '0');
  }

  async function save(e: SubmitEvent) {
    e.preventDefault();
    if (perm < 0) {
      error = t('Nhập số có 3 hoặc 4 chữ số từ 0 đến 7, như 644 hoặc 755.');
      return;
    }
    busy = true;
    error = '';
    try {
      await run(perm, deep && dirs);
      onclose();
    } catch (err) {
      error = errText(err);
    } finally {
      busy = false;
    }
  }
</script>

<Dialog title={entries.length > 1 ? t('Quyền của {0} mục', entries.length) : t('Quyền của {0}', entries[0].name)} {onclose}>
  <form novalidate onsubmit={save}>
    <table>
      <thead>
        <tr><td></td>{#each WHAT as w (w.bit)}<th scope="col">{w.name}</th>{/each}</tr>
      </thead>
      <tbody>
        {#each WHO as who (who.shift)}
          <tr>
            <th scope="row">{who.name}</th>
            {#each WHAT as w (w.bit)}
              {@const mask = w.bit << who.shift}
              <td><input type="checkbox" aria-label="{who.name}: {w.name}" checked={perm >= 0 && (perm & mask) !== 0} onchange={() => flip(mask)} /></td>
            {/each}
          </tr>
        {/each}
      </tbody>
    </table>
    <div class="field num">
      <label for="md-num">{t('Dạng số')}</label>
      <!-- svelte-ignore a11y_autofocus -->
      <input id="md-num" class="input mono" autofocus bind:value={text} maxlength="4" inputmode="numeric" autocomplete="off" aria-invalid={!!error} aria-describedby="md-err" />
    </div>
    {#if dirs}
      <label class="check" for="md-deep">
        <input id="md-deep" type="checkbox" bind:checked={deep} />
        <span>{t('Áp dụng cho mọi thứ bên trong')}<span class="hint">{t('Thư mục được thêm quyền Chạy ở chỗ có quyền Đọc, để vẫn mở được.')}</span></span>
      </label>
    {/if}
    <p class="err" id="md-err" role="alert">{error}</p>
    <div class="btns">
      <button class="btn primary" type="submit" disabled={busy}>{#if busy}<span class="spin"></span>{/if}{t('Đổi quyền')}</button>
      <button class="btn" type="button" onclick={onclose}>{t('Hủy')}</button>
    </div>
  </form>
</Dialog>

<style>
  form { display: flex; flex-direction: column; gap: 15px; }
  table { border-collapse: collapse; }
  th { padding: 6px 4px; font-size: 13px; font-weight: 600; color: var(--text-2); }
  tbody th { text-align: left; font-weight: 400; }
  td { text-align: center; padding: 5px 4px; }
  td input { width: 18px; height: 18px; margin: 0; accent-color: var(--accent); cursor: pointer; vertical-align: middle; }
  .num { width: 110px; }
  .btns { display: flex; gap: 10px; }
</style>
