<script lang="ts">
  import { t } from '../lib/i18n.svelte';
  import Icon from './Icon.svelte';

  // A password field with a reveal button. onreveal, when given, runs before the
  // first reveal (used to fetch a saved password only when asked).
  let {
    id,
    value = $bindable(''),
    placeholder = '',
    invalid = false,
    disabled = false,
    autofocus = false,
    onreveal,
    oninput,
    onenter,
    describedby,
  }: {
    id: string;
    value?: string;
    placeholder?: string;
    invalid?: boolean;
    disabled?: boolean;
    autofocus?: boolean;
    onreveal?: () => Promise<boolean>;
    oninput?: () => void;
    onenter?: () => void;
    describedby?: string;
  } = $props();

  let shown = $state(false);
  let busy = $state(false);
  let el: HTMLInputElement;

  $effect(() => {
    if (autofocus) el?.focus();
  });

  async function toggle() {
    if (!shown && onreveal) {
      busy = true;
      const ok = await onreveal();
      busy = false;
      if (!ok) return;
    }
    shown = !shown;
  }
</script>

<div class="pw">
  <!-- The attribute is for dialogs, which set the focus themselves when they open. -->
  <!-- svelte-ignore a11y_autofocus -->
  <input
    bind:this={el}
    {autofocus}
    {id}
    class="input"
    type={shown ? 'text' : 'password'}
    bind:value
    {placeholder}
    {disabled}
    autocomplete="off"
    spellcheck="false"
    aria-invalid={invalid}
    aria-describedby={describedby}
    oninput={() => oninput?.()}
    onkeydown={(e) => {
      if (e.key === 'Enter' && onenter) {
        e.preventDefault();
        onenter();
      }
    }}
  />
  <button
    class="ghost icon-btn eye"
    type="button"
    onclick={toggle}
    disabled={busy || disabled}
    aria-label={shown ? t('Ẩn mật khẩu') : t('Hiện mật khẩu')}
    aria-pressed={shown}
    aria-controls={id}
  >
    <Icon name={shown ? 'eyeoff' : 'eye'} size={18} />
  </button>
</div>

<style>
  .pw { display: flex; align-items: center; gap: 8px; }
  .pw .input { flex: 1; }
  .eye { flex: none; width: 42px; height: 42px; }
</style>
