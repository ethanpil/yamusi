<script lang="ts">
  import { api, call } from '$lib/api/client';
  import type { BackupCopy, RestoreResult } from '$lib/api/types';
  import { upload } from '$lib/api/upload';
  import { isolated } from '$lib/bidi';
  import { questions } from '$lib/questions.svelte';
  import { resource } from '$lib/resource.svelte';
  import { toasts } from '$lib/toasts.svelte';
  import Button from '$lib/ui/Button.svelte';
  import Menu from '$lib/ui/Menu.svelte';
  import PageHeader from '$lib/ui/PageHeader.svelte';
  import { fileSize, moment } from './backup';
  import { drawings } from './glyphs';
  import { restore } from './restore.svelte';
  import Row from './Row.svelte';
  import Section from './Section.svelte';

  /** As much as the server takes. */
  const maxBytes = 1024 ** 3;

  // Another tab can restore a backup, too. That always changes the settings.
  const copies = resource(() => call(api.GET('/api/v1/backup/copies')), ['settings']);

  let input = $state<HTMLInputElement>();

  function download(path: string) {
    const link = document.createElement('a');
    link.href = path;
    link.download = '';
    link.click();
  }

  const address = ({ name }: BackupCopy) => `/api/v1/backup/copies/${encodeURIComponent(name)}`;

  /** Asks first. Then send does it, and gets the signal to cancel an upload. */
  async function replace(what: string, send: (signal: AbortSignal) => Promise<RestoreResult>) {
    if (restore.sent !== null) return;
    const answer = await questions.ask({
      title: `Restore ${what}?`,
      body:
        'This replaces your settings, groups, playlists, favorites, stations, scenes, schedules, and announcements. ' +
        'Yamusi saves a copy of them first.',
      options: [{ id: 'restore', label: 'Restore backup' }],
    });
    if (!answer) return;
    await restore.run(send);
    void copies.load();
  }

  function choose(event: Event & { currentTarget: HTMLInputElement }) {
    const file = event.currentTarget.files?.[0];
    event.currentTarget.value = ''; // The same file can be chosen again.
    if (!file) return;
    if (file.size > maxBytes) {
      toasts.show('This file is too large. Choose a yamusi backup.', { tone: 'error' });
      return;
    }
    void replace(isolated(file.name), (signal) =>
      upload('/api/v1/backup/restore', file, { signal, onprogress: (part) => (restore.sent = part) }),
    );
  }

  function restoreCopy(copy: BackupCopy) {
    void replace(`the copy from ${moment(copy.createdAt)}`, () => {
      restore.sent = 1; // It is on the server.
      return upload(`${address(copy)}/restore`, new Blob());
    });
  }

  // Someone who leaves the page during the upload doesn't want it anymore.
  $effect(() => () => restore.cancel());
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

<style>
  .muted {
    margin-bottom: 28px;
  }
</style>
