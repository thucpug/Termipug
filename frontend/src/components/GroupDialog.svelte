<script lang="ts">
  import { api, errText } from '../lib/api';
  import { t } from '../lib/i18n.svelte';
  import { loadList } from '../lib/state.svelte';
  import type { GroupView } from '../lib/types';
  import Dialog from './Dialog.svelte';

  // Everything about one group: name, sharing, delete. Opened by ⋮ on the group.
  let {
    group,
    onshare,
    ondelete,
    onleave,
    onclose,
  }: { group: GroupView; onshare: () => void; ondelete: () => void; onleave: () => void; onclose: () => void } = $props();

  // svelte-ignore state_referenced_locally
  let name = $state(group.name);
  let busy = $state(false);
  let error = $state('');

  async function rename(e: SubmitEvent) {
    e.preventDefault();
    if (name.trim() === group.name) return onclose();
    busy = true;
    error = '';
    try {
      await api.SaveGroup(group.id, name);
      await loadList();
      onclose();
    } catch (err) {
      error = errText(err);
    } finally {
      busy = false;
    }
  }
</script>

<Dialog title={t('Nhóm {0}', group.name)} {onclose}>
  {#if group.readOnly}
    <p class="lead">
      {#if group.canAdd}
        {group.sharedBy
          ? t('{0} chia sẻ nhóm này cho bạn với quyền Sửa: bạn kết nối, thêm host và sửa host trong nhóm được, cả nhóm cùng thấy.', group.sharedBy)
          : t('Một người chia sẻ nhóm này cho bạn với quyền Sửa: bạn kết nối, thêm host và sửa host trong nhóm được, cả nhóm cùng thấy.')}
      {:else}
        {group.sharedBy
          ? t('{0} chia sẻ nhóm này cho bạn với quyền Xem: bạn kết nối và dùng lệnh lưu sẵn được.', group.sharedBy)
          : t('Một người chia sẻ nhóm này cho bạn với quyền Xem: bạn kết nối và dùng lệnh lưu sẵn được.')}
      {/if}
    </p>
    <div class="actions">
      <button class="btn danger" type="button" onclick={onleave}>{t('Rời nhóm')}</button>
      <button class="btn" type="button" onclick={onclose}>{t('Đóng')}</button>
    </div>
  {:else}
    <form class="rename" onsubmit={rename}>
      <label for="gd-name">{t('Tên nhóm')}</label>
      <div class="line">
        <input id="gd-name" class="input" bind:value={name} disabled={busy} autocomplete="off" aria-invalid={!!error} aria-describedby="gd-err" />
        <button class="btn" type="submit" disabled={busy || !name.trim()}>{t('Lưu tên')}</button>
      </div>
      <p class="err" id="gd-err" role="alert">{error}</p>
    </form>
    <p class="lead">
      {group.shared ? t('Đang chia sẻ với {0}. Bấm Quản lý chia sẻ để đổi quyền Xem hoặc Sửa và chọn VPS được chia sẻ.', group.recipients.join(', ')) : t('Nhóm này chỉ mình bạn thấy.')}
    </p>
    <div class="actions">
      <button class="btn" type="button" onclick={onshare}>{group.shared ? t('Quản lý chia sẻ') : t('Chia sẻ nhóm')}</button>
      <button class="btn danger" type="button" onclick={ondelete}>{t('Xóa nhóm')}</button>
    </div>
  {/if}
</Dialog>

<style>
  .rename { display: flex; flex-direction: column; gap: 6px; }
  .rename label { font-size: 13px; color: var(--text-2); }
  .line { display: flex; gap: 8px; }
  .line .input { flex: 1; min-width: 0; }
  .err:empty { display: none; }
  .actions { display: flex; flex-wrap: wrap; justify-content: space-between; gap: 10px; }
</style>
