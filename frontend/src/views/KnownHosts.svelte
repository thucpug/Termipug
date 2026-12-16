<script lang="ts">
  import Confirm from '../components/Confirm.svelte';
  import { api, errText } from '../lib/api';
  import { fmtDate, keyTypeName } from '../lib/text';
  import type { KnownHostView } from '../lib/types';

  let rows = $state<KnownHostView[] | null>(null);
  let error = $state('');
  let del = $state<KnownHostView | null>(null);

  async function load() {
    try {
      rows = (await api.KnownHosts()) ?? [];
      error = '';
    } catch (e) {
      error = errText(e);
    }
  }
  $effect(() => {
    void load();
  });
</script>

<main class="page">
  <h1>Known Hosts</h1>
  <p class="lead intro">Dấu vân tay của các VPS bạn đã tin. Nếu một VPS đổi key, Termipug sẽ chặn và báo cho bạn.</p>
  <p class="err" role="alert">{error}</p>
  {#if rows && rows.length}
    <div class="scroll">
      <table class="tbl">
        <thead>
          <tr>
            <th scope="col" style:width="24%">VPS</th>
            <th scope="col" style:width="12%">Loại key</th>
            <th scope="col" style:width="40%">Fingerprint</th>
            <th scope="col" style:width="14%">Tin từ</th>
            <th scope="col" style:width="10%"><span class="sr-only">Thao tác</span></th>
          </tr>
        </thead>
        <tbody>
          {#each rows as r (r.id)}
            <tr>
              <th scope="row" class="vps">{r.hostName || r.addr}<div class="mono addr">{r.addr}</div></th>
              <td>{keyTypeName(r.type)}</td>
              <td class="mono fp">{r.fingerprint}</td>
              <td class="muted">{fmtDate(r.addedAt)}</td>
              <td><button class="ghost warn del" type="button" aria-label="Xóa key của {r.hostName || r.addr}" onclick={() => (del = r)}>Xóa</button></td>
            </tr>
          {/each}
        </tbody>
      </table>
    </div>
  {:else if rows}
    <div class="empty"><strong>Chưa tin VPS nào</strong><span>Lần đầu kết nối một VPS, Termipug hỏi bạn và ghi dấu vân tay vào đây.</span></div>
  {/if}
</main>

{#if del}
  {@const r = del}
  <Confirm
    title="Xóa key của {r.hostName || r.addr}?"
    text="Lần kết nối sau, Termipug sẽ hỏi lại như lần đầu."
    action="Xóa"
    run={async () => {
      await api.DeleteKnownHost(r.id);
      await load();
    }}
    onclose={() => (del = null)}
  />
{/if}

<style>
  .intro { max-width: 640px; }
  .scroll { overflow-x: auto; }
  table { min-width: 820px; }
  .vps { font-weight: 600; }
  .addr { font-size: 12.5px; font-weight: 400; color: var(--text-3); }
  .fp { font-size: 12.5px; overflow-wrap: anywhere; user-select: text; }
  .muted { color: var(--text-3); }
  .del { height: 34px; padding: 0 10px; }
  .empty { display: flex; flex-direction: column; gap: 6px; padding: 24px; border: 1px dashed var(--line-mid); border-radius: var(--r-card); }
  .empty span { color: var(--text-3); }
</style>
