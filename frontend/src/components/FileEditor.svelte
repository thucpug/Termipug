<script lang="ts">
  import { onMount } from 'svelte';
  import { api, errText } from '../lib/api';
  import { t } from '../lib/i18n.svelte';
  import { retry, type Tab } from '../lib/state.svelte';
  import Dialog from './Dialog.svelte';

  // Edits one small text file of the VPS. What was typed is only thrown away
  // after a question, also when the connection or the session ends meanwhile.
  let { tab, path, onclose }: { tab: Tab; path: string; onclose: () => void } = $props();

  let text = $state('');
  let saved = $state.raw(''); // as on the VPS
  let crlf = false;
  let stamp = '';
  let ready = $state(false);
  let busy = $state(false);
  let error = $state('');
  let note = $state(false); // just saved
  let ask = $state<'' | 'changed' | 'leave'>('');
  let area = $state<HTMLTextAreaElement>();

  const dirty = $derived(ready && text !== saved);
  const offline = $derived(tab.state !== 'open');

  $effect(() => {
    tab.unsaved = dirty;
    return () => (tab.unsaved = false);
  });

  onMount(() => void load());

  async function load() {
    busy = true;
    error = '';
    try {
      const x = await api.ReadFile(tab.sid, path);
      text = saved = x.text;
      crlf = x.crlf;
      stamp = x.stamp;
      ready = true;
      ask = '';
      setTimeout(() => {
        area?.focus();
        area?.setSelectionRange(0, 0);
      });
    } catch (e) {
      error = errText(e);
    } finally {
      busy = false;
    }
  }

  async function save(force = false): Promise<boolean> {
    if (busy || !ready) return false;
    if (!dirty && !force) return true;
    busy = true;
    error = '';
    note = false;
    const sent = text;
    try {
      const r = await api.SaveFile(tab.sid, path, sent, crlf, force ? '' : stamp);
      if (r.changed) {
        ask = 'changed';
        return false;
      }
      saved = sent;
      stamp = r.stamp;
      goOn();
      note = true;
      return true;
    } catch (e) {
      error = errText(e);
      return false;
    } finally {
      busy = false;
    }
  }

  /** Back to typing, after an answer. */
  function goOn() {
    ask = '';
    area?.focus();
  }

  function close() {
    if (dirty) ask = 'leave';
    else onclose();
  }

  async function saveAndClose() {
    if ((await save()) && !dirty) onclose();
  }

  function key(e: KeyboardEvent) {
    if (e.ctrlKey && !e.altKey && e.key.toLowerCase() === 's') {
      e.preventDefault();
      void save();
    } else if (e.key === 'Tab' && !e.ctrlKey && !e.altKey && !e.shiftKey && e.target === area) {
      e.preventDefault();
      // insertText keeps undo working; a file that indents with tabs goes on with them.
      document.execCommand('insertText', false, /^\t/m.test(text) ? '\t' : '  ');
    }
  }
</script>

<Dialog title={path.replace(/.*\//, '')} onclose={close} width={980}>
  <!-- svelte-ignore a11y_no_static_element_interactions -->
  <div class="ed" onkeydown={key}>
    <p class="path mono">{tab.title}: {path}</p>
    {#if ready}
      <textarea bind:this={area} bind:value={text} class="input mono" aria-label={t('Nội dung {0}', path)} wrap="off" spellcheck="false" autocomplete="off" oninput={() => (note = false)}></textarea>
    {:else if busy}
      <p class="lead"><span class="spin"></span> {t('Đang mở file')}</p>
    {/if}
    {#if error}<p class="err" role="alert">{error}</p>{/if}

    {#if ask === 'changed'}
      <div class="note-warn" role="alert">
        <span>{t('Có người vừa sửa hoặc xóa file này trên VPS. Ghi đè thì mất phần họ sửa, lấy bản trên VPS thì mất phần bạn sửa.')}</span>
      </div>
      <div class="btns">
        <button class="btn danger" type="button" disabled={busy} onclick={() => save(true)}>{t('Ghi đè')}</button>
        <button class="btn" type="button" disabled={busy} onclick={load}>{t('Lấy bản trên VPS')}</button>
        <button class="btn" type="button" onclick={goOn}>{t('Để sau')}</button>
      </div>
    {:else if ask === 'leave'}
      <div class="note-warn" role="alert"><span>{t('Bạn chưa lưu thay đổi.')}</span></div>
      <div class="btns">
        <button class="btn primary" type="button" disabled={busy || offline} onclick={saveAndClose}>{t('Lưu rồi đóng')}</button>
        <button class="btn danger" type="button" onclick={onclose}>{t('Bỏ thay đổi')}</button>
        <button class="btn" type="button" onclick={goOn}>{t('Sửa tiếp')}</button>
      </div>
    {:else}
      <div class="btns">
        {#if ready}<button class="btn primary" type="button" disabled={busy || offline || !dirty} onclick={() => save()} title="Ctrl+S">{t('Lưu')}</button>{/if}
        <button class="btn" type="button" onclick={close}>{t('Đóng')}</button>
        {#if offline}
          <span class="st">{tab.state === 'connecting' ? t('Đang kết nối lại') : t('VPS đang mất kết nối nên chưa lưu được.')}</span>
          {#if tab.state === 'lost'}<button class="linkbtn" type="button" onclick={() => retry(tab, 0, 0)}>{t('Kết nối lại')}</button>{/if}
        {:else if dirty}<span class="st">{t('Chưa lưu')}</span>
        {:else if note}<span class="st" role="status">{t('Đã lưu.')}</span>{/if}
      </div>
    {/if}
  </div>
</Dialog>

<style>
  .ed { display: flex; flex-direction: column; gap: 12px; }
  .path { font-size: 12.5px; color: var(--text-4); overflow-wrap: anywhere; user-select: text; }
  textarea.input { height: calc(100vh - 300px); min-height: 160px; resize: none; font-size: 13px; line-height: 1.5; white-space: pre; tab-size: 4; }
  .lead { display: flex; align-items: center; gap: 10px; }
  .btns { display: flex; flex-wrap: wrap; align-items: center; gap: 10px; }
  .st { font-size: 13px; color: var(--text-3); }
</style>
