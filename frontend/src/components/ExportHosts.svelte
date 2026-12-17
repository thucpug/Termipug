<script lang="ts">
  import { SvelteSet } from 'svelte/reactivity';
  import { api, errText } from '../lib/api';
  import { t } from '../lib/i18n.svelte';
  import { app, filterHosts, toast } from '../lib/state.svelte';
  import Dialog from './Dialog.svelte';
  import DistroLogo from './DistroLogo.svelte';
  import PasswordInput from './PasswordInput.svelte';

  // Puts chosen hosts into a file with a password, for another computer.
  let { onclose }: { onclose: () => void } = $props();

  // Those of somebody else are theirs to give away.
  const own = $derived(app.hosts.filter((h) => !h.readOnly));
  let query = $state('');
  const shown = $derived(filterHosts(own, '', query));
  // What the list behind shows is what is meant, most of the time.
  // svelte-ignore state_referenced_locally
  const ticked = new SvelteSet(app.group ? filterHosts(own, app.group, '').map((h) => h.id) : []);
  const all = $derived(shown.length > 0 && shown.every((h) => ticked.has(h.id)));
  const groups = $derived(app.groups.filter((g) => !g.readOnly && g.count));

  let logins = $state(true);
  let notes = $state(false);
  let pw = $state('');
  let pw2 = $state('');
  let busy = $state(false);
  let error = $state('');

  const chosen = $derived(own.filter((h) => ticked.has(h.id)));
  const bare = $derived(logins ? chosen.filter((h) => h.auth === 'machine').length : 0);

  function set(ids: string[], on: boolean) {
    for (const id of ids) on ? ticked.add(id) : ticked.delete(id);
  }

  async function save(e: SubmitEvent) {
    e.preventDefault();
    error = !chosen.length
      ? t('Hãy tích ít nhất một VPS để xuất.')
      : [...pw].length < 8
        ? t('Mật khẩu của file cần ít nhất 8 ký tự.')
        : pw !== pw2
          ? t('Hai lần nhập mật khẩu không giống nhau.')
          : '';
    if (error) return;
    busy = true;
    try {
      const n = chosen.length;
      const name = await api.ExportHosts({ ids: chosen.map((h) => h.id), password: pw, logins, notes });
      if (!name) return; // the dialog was cancelled
      onclose();
      toast(() => t('Đã xuất {0} VPS ra {1}.', n, name));
    } catch (err) {
      error = errText(err);
    } finally {
      busy = false;
    }
  }
</script>

<Dialog title={t('Xuất VPS ra file')} {onclose} width={560}>
  <form novalidate onsubmit={save}>
    <p class="lead">{t('Chọn VPS để mang sang máy khác có Termipug. Đây là bản chép một lần, sửa ở máy này thì máy kia không tự đổi theo.')}</p>

    <div class="pick">
      <input class="input" bind:value={query} aria-label={t('Tìm VPS')} placeholder={t('Tìm VPS')} autocomplete="off" spellcheck="false" onkeydown={(e) => e.key === 'Enter' && e.preventDefault()} />
      {#if groups.length}
        <div class="groups">
          {#each groups as g (g.id)}
            {@const ids = own.filter((h) => h.groupIds.includes(g.id)).map((h) => h.id)}
            {@const on = ids.every((id) => ticked.has(id))}
            <button class="chip" type="button" aria-pressed={on} onclick={() => set(ids, !on)}>{g.name}<span class="n">{ids.length}</span></button>
          {/each}
        </div>
      {/if}
      <label class="row all"><input type="checkbox" checked={all} onchange={() => set(shown.map((h) => h.id), !all)} disabled={!shown.length} /><span class="n1">{t('Tất cả')}</span><span class="cnt">{t('Đã chọn {0}/{1}', chosen.length, own.length)}</span></label>
      <ul>
        {#each shown as h (h.id)}
          <li>
            <label class="row">
              <input type="checkbox" checked={ticked.has(h.id)} onchange={(e) => set([h.id], e.currentTarget.checked)} />
              <DistroLogo os={h.os} tile={false} size={16} />
              <span class="n1">{h.name}</span>
              <span class="a mono">{h.user}@{h.addr}</span>
            </label>
          </li>
        {:else}<li class="none">{t('Không có VPS nào khớp.')}</li>{/each}
      </ul>
    </div>

    <label class="check" for="ex-log"><input id="ex-log" type="checkbox" bind:checked={logins} /><span>{t('Kèm mật khẩu và key đăng nhập')}</span></label>
    <label class="check" for="ex-note"><input id="ex-note" type="checkbox" bind:checked={notes} /><span>{t('Kèm ghi chú và ngày hết hạn')}</span></label>
    {#if bare}<p class="note-info">{t('{0} VPS đăng nhập bằng key riêng của máy này. Key đó không đi theo file, nên máy kia sẽ hỏi mật khẩu.', bare)}</p>{/if}

    <div class="two">
      <div class="field"><label for="ex-pw">{t('Mật khẩu của file')}</label><PasswordInput id="ex-pw" bind:value={pw} invalid={!!error && chosen.length > 0} describedby="ex-err" /></div>
      <div class="field"><label for="ex-pw2">{t('Nhập lại mật khẩu')}</label><PasswordInput id="ex-pw2" bind:value={pw2} invalid={!!error && chosen.length > 0} describedby="ex-err" /></div>
    </div>
    <p class="hint">{t('Ai có file và mật khẩu này đều vào được các VPS đó. Hãy gửi file và mật khẩu bằng hai đường khác nhau.')}</p>
    <p class="err" id="ex-err" role="alert">{error}</p>
    <div class="btns">
      <button class="btn primary" type="submit" disabled={busy}>{#if busy}<span class="spin"></span>{/if}{chosen.length ? t('Xuất {0} VPS', chosen.length) : t('Xuất')}</button>
      <button class="btn" type="button" onclick={onclose}>{t('Hủy')}</button>
    </div>
  </form>
</Dialog>

<style>
  form { display: flex; flex-direction: column; gap: 13px; }
  .pick { display: flex; flex-direction: column; border: 1px solid var(--line-mid); border-radius: var(--r-box); padding: 10px; gap: 8px; }
  .pick .input { height: 36px; }
  .groups { display: flex; flex-wrap: wrap; gap: 6px; }
  .groups .chip { height: 30px; padding: 0 11px; font-size: 13px; }
  ul { list-style: none; margin: 0; padding: 0; max-height: min(230px, calc(100vh - 560px)); min-height: 96px; overflow-y: auto; }
  .row { display: flex; align-items: center; gap: 10px; height: 34px; padding: 0 8px; border-radius: 7px; cursor: pointer; }
  li .row:hover { background: var(--bg-hover); }
  .row input { flex: none; width: 17px; height: 17px; margin: 0; accent-color: var(--accent); cursor: pointer; }
  .row :global(svg) { flex: none; }
  .all { border-bottom: 1px solid var(--line); border-radius: 0; }
  .n1 { flex: 0 1 auto; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; font-weight: 600; }
  .a, .cnt { flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; text-align: right; font-size: 12px; color: var(--text-4); }
  .none { padding: 12px 8px; font-size: 13px; color: var(--text-4); }
  .two { display: flex; gap: 12px; }
  .two .field { flex: 1 1 0; }
  .hint { font-size: 13px; line-height: 1.45; color: var(--text-4); }
  .btns { display: flex; gap: 10px; }
</style>
