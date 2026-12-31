<script lang="ts">
  import { isolated, isolatedPath } from '$lib/bidi';
  import { api, call } from '$lib/api/client';
  import type { Settings, Source } from '$lib/api/types';
  import { count, facts } from '$lib/format';
  import { questions } from '$lib/questions.svelte';
  import { resource } from '$lib/resource.svelte';
  import { toasts } from '$lib/toasts.svelte';
  import Button from '$lib/ui/Button.svelte';
  import EmptyState from '$lib/ui/EmptyState.svelte';
  import { glyphs } from '$lib/ui/glyphs';
  import Loaded from '$lib/ui/Loaded.svelte';
  import Menu from '$lib/ui/Menu.svelte';
  import PageHeader from '$lib/ui/PageHeader.svelte';
  import Select from '$lib/ui/Select.svelte';
  import Unloaded from '$lib/ui/Unloaded.svelte';
  import FieldDialog from './FieldDialog.svelte';
  import FolderDialog from './FolderDialog.svelte';
  import { drawings } from './glyphs';
  import { removing } from './removing.svelte';
  import Row from './Row.svelte';
  import ScanStatus from './ScanStatus.svelte';
  import Section from './Section.svelte';

  const schedules: { value: Settings['scanEvery']; label: string }[] = [
    { value: 'hourly', label: 'Every hour' },
    { value: 'daily', label: 'Every day' },
    { value: 'weekly', label: 'Every week' },
    { value: 'monthly', label: 'Every month' },
    { value: 'manual', label: 'Off' },
  ];

  const folders = resource(() => call(api.GET('/api/v1/library/sources')));
  const general = resource(() => call(api.GET('/api/v1/settings')), ['settings']);

  let adding = $state(false);
  let renaming = $state.raw<Source | null>(null);
  let moving = $state.raw<Source | null>(null);

  async function add(path: string) {
    await call(api.POST('/api/v1/library/sources', { body: { path } }));
    toasts.show('Folder added');
  }

  async function change(folder: Source, { path = folder.path, name = folder.name }) {
    const params = { path: { id: folder.id } };
    await call(api.PUT('/api/v1/library/sources/{id}', { params, body: { path, name } }));
    await folders.load();
  }

  async function remove({ id, name }: Source) {
    const answer = await questions.ask({
      title: `Remove ${isolated(name)}?`,
      body: 'Its songs lose their favorites and play counts. The files stay.',
      options: [{ id: 'remove', label: 'Remove folder' }],
    });
    if (!answer) return;
    removing.add(id);
    try {
      await call(api.DELETE('/api/v1/library/sources/{id}', { params: { path: { id } } }));
      toasts.show(`${isolated(name)} removed`);
    } catch (error) {
      toasts.error(error);
    } finally {
      await folders.load();
      removing.delete(id);
    }
  }

  async function schedule(scanEvery: Settings['scanEvery']) {
    try {
      await call(api.PATCH('/api/v1/settings', { body: { scanEvery } }));
    } catch (error) {
      toasts.error(error);
    }
    await general.load();
  }
</script>

<PageHeader title="Music folders" back={{ label: 'Settings', href: '/settings' }}>
  {#snippet actions()}
    <Button variant="primary" onclick={() => (adding = true)}>Add folder</Button>
  {/snippet}
</PageHeader>

<Loaded resource={folders}>
  {#snippet children({ items })}
    {const unreadable = $derived(items.reduce((sum, folder) => sum + folder.unreadableCount, 0))}
    <Section>
      {#each items as folder (folder.id)}
        {const busy = $derived(removing.has(folder.id))}
        <Row
          icon={drawings.folder}
          title={folder.name}
          detail={busy ? 'Removing…' : facts(count(folder.trackCount, 'song'), isolatedPath(folder.readablePath ?? folder.path))}
          problem={busy ? '' : folder.problem}
        >
          {#snippet end()}
            {#if !busy}
              <Menu
                label={`More for ${isolated(folder.name)}`}
                items={[
                  { label: 'Rename', run: () => (renaming = folder) },
                  { label: 'Change location', run: () => (moving = folder) },
                  { label: 'Remove folder', run: () => remove(folder), danger: true },
                ]}
              />
            {/if}
          {/snippet}
        </Row>
      {:else}
        <EmptyState text="No music folders yet" />
      {/each}
      {#if unreadable}
        <Row
          href="/settings/folders/unreadable"
          icon={glyphs.warning}
          title={`${count(unreadable, 'song')} can't be read`}
        />
      {/if}
    </Section>
    {#if items.length}
      <Section title="Scan">
        <ScanStatus known={items.map((folder) => folder.problem)} />
      </Section>
      <Section>
        <Select
          label="Scheduled scan"
          value={general.data?.scanEvery ?? 'daily'}
          options={schedules}
          disabled={!general.data}
          onchange={schedule}
        />
        <Unloaded resource={general} />
      </Section>
    {/if}
  {/snippet}
</Loaded>

{#if adding}
  <FolderDialog
    title="Add folder"
    beside={folders.data?.items.at(-1)?.path}
    onsave={add}
    onclose={() => (adding = false)}
  />
{:else if moving}
  {const folder = $derived(moving)}
  <FolderDialog
    title={`Where is ${isolated(folder.name)} now?`}
    beside={folder.path}
    onsave={(path) => change(folder, { path })}
    onclose={() => (moving = null)}
  />
{:else if renaming}
  {const folder = $derived(renaming)}
  <FieldDialog
    title="Rename folder"
    label="Name"
    value={folder.name}
    action="Save name"
    required="Enter a name."
    input={{ maxlength: 100 }}
    onsave={(name) => change(folder, { name })}
    onclose={() => (renaming = null)}
  />
{/if}
