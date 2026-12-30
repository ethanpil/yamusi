<script lang="ts">
  import { api, call } from '$lib/api/client';
  import type { BackupCopy, RestoreResult } from '$lib/api/types';
  import { upload } from '$lib/api/upload';
  import { isolated } from '$lib/bidi';
  import { questions } from '$lib/questions.svelte';
  import { resource } from '$lib/resource.svelte';
  import { toasts } from '$lib/toasts.svelte';
  import Button from '$lib/ui/Button.svelte';
  import Dialog from '$lib/ui/Dialog.svelte';
  import Menu from '$lib/ui/Menu.svelte';
  import PageHeader from '$lib/ui/PageHeader.svelte';
  import { fileSize, moment } from './backup';
  import { drawings } from './glyphs';
  import Row from './Row.svelte';
  import Section from './Section.svelte';

  /** As much as the server takes. */
  const maxBytes = 1024 ** 3;

  // Another tab can restore a backup, too. That always changes the settings.
  const copies = resource(() => call(api.GET('/api/v1/backup/copies')), ['settings']);

  let input = $state<HTMLInputElement>();
  /** How much of the file is sent, from 0 to 1, while a restore runs. */
  let sent = $state<number | null>(null);
  let warnings = $state.raw<string[]>([]);
  let request: AbortController | null = null;

  function download(path: string) {
    const link = document.createElement('a');
    link.href = path;
    link.download = '';
    link.click();
  }

  const address = ({ name }: BackupCopy) => `/api/v1/backup/copies/${encodeURIComponent(name)}`;

  /** Asks first. Then send does it, and gets the signal to cancel an upload. */
  async function restore(what: string, send: (signal: AbortSignal) => Promise<RestoreResult>) {
    if (sent !== null) return;
    const answer = await questions.ask({
      title: `Restore ${what}?`,
      body:
        'This replaces your settings, groups, playlists, favorites, stations, scenes, schedules, and announcements. ' +
        'Yamusi saves a copy of them first.',
      options: [{ id: 'restore', label: 'Restore backup' }],
    });
    if (!answer) return;
    const { signal } = (request = new AbortController());
    sent = 0;
    try {
      const result = await send(signal);
      warnings = result.warnings;
      if (!warnings.length) toasts.show('Backup restored');
    } catch (error) {
      if (!signal.aborted) toasts.error(error);
    } finally {
      sent = null;
      void copies.load();
    }
  }

  function choose(event: Event & { currentTarget: HTMLInputElement }) {
    const file = event.currentTarget.files?.[0];
    event.currentTarget.value = ''; // The same file can be chosen again.
    if (!file) return;
    if (file.size > maxBytes) {
      toasts.show('This file is too large. Choose a yamusi backup.', { tone: 'error' });
      return;
    }
    void restore(isolated(file.name), (signal) =>
      upload('/api/v1/backup/restore', file, { signal, onprogress: (part) => (sent = part) }),
    );
  }

  function restoreCopy(copy: BackupCopy) {
    void restore(`the copy from ${moment(copy.createdAt)}`, () => {
      sent = 1; // It is on the server.
      return upload(`${address(copy)}/restore`, new Blob());
    });
  }

  /** Once the server has the file, it finishes what it began. */
  function cancel() {
    if (sent !== null && sent < 1) request?.abort();
  }

  // Someone who leaves the page during the upload doesn't want it anymore.
  $effect(() => cancel);
</script>

<PageHeader title="Backup" back={{ label: 'Settings', href: '/settings' }}>
  {#snippet actions()}
    <Button variant="primary" onclick={() => download('/api/v1/backup')}>Download backup</Button>
    <Button onclick={() => input?.click()}>Restore from file</Button>
    <input
      bind:this={input}
      type="file"
      accept=".zip,application/zip"
      aria-label="Backup file"
      hidden
      onchange={choose}
    />
  {/snippet}
</PageHeader>

<p class="muted">Music, password, and API tokens aren't included.</p>

{#if copies.data?.items.length}
  <Section title="Copies before restores">
    {#each copies.data.items as copy (copy.name)}
      <Row
        icon={drawings.backup}
        title={moment(copy.createdAt)}
        detail={fileSize(copy.size)}
        onclick={() => restoreCopy(copy)}
      >
        {#snippet end()}
          <Menu
            label={`More for ${moment(copy.createdAt)}`}
            items={[
              { label: 'Restore copy', run: () => restoreCopy(copy) },
              { label: 'Download copy', run: () => download(address(copy)) },
            ]}
          />
        {/snippet}
      </Row>
    {/each}
  </Section>
{/if}

{#if sent !== null}
  {const percent = $derived(Math.floor(sent * 100))}
  <Dialog open title="Restore backup" onclose={cancel}>
    <p role="status">{percent < 100 ? 'Uploading…' : 'Restoring…'}</p>
    <progress max="100" value={percent < 100 ? percent : undefined} aria-label="Progress"></progress>
    {#snippet actions()}
      {#if percent < 100}<Button variant="plain" onclick={cancel}>Cancel</Button>{/if}
    {/snippet}
  </Dialog>
{:else if warnings.length}
  <Dialog open title="Restored with problems" onclose={() => (warnings = [])}>
    <ul>
      {#each warnings as warning, i (i)}<li>{warning}</li>{/each}
    </ul>
    {#snippet actions()}
      <Button variant="primary" onclick={() => (warnings = [])}>Close</Button>
    {/snippet}
  </Dialog>
{/if}

<style>
  .muted {
    margin-bottom: 28px;
  }

  progress {
    width: 100%;
    margin: 10px 0 12px;
    accent-color: var(--accent);
  }

  ul {
    display: flex;
    flex-direction: column;
    gap: 10px;
    margin: 0;
    padding: 0;
    list-style: none;
    overflow-wrap: anywhere;
    line-height: 1.35;
  }
</style>
