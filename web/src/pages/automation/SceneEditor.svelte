<script lang="ts">
  import { untrack } from 'svelte';
  import { api, call, saveOr } from '$lib/api/client';
  import type { IconName, SceneInput, SceneZone } from '$lib/api/types';
  import type { Content, SceneForm } from '$lib/automation.svelte';
  import { isolated } from '$lib/bidi';
  import { house } from '$lib/house.svelte';
  import { icons } from '$lib/icons';
  import { mounted } from '$lib/mounted';
  import { router } from '$lib/router.svelte';
  import { toasts } from '$lib/toasts.svelte';
  import Editor from '$lib/ui/Editor.svelte';
  import IconPicker from '$lib/ui/IconPicker.svelte';
  import Select from '$lib/ui/Select.svelte';
  import Switch from '$lib/ui/Switch.svelte';
  import Field from '../settings/Field.svelte';
  import ContentPart from './ContentPart.svelte';
  import ContentPicker from './ContentPicker.svelte';
  import { hasOrder, misfit } from './kinds';
  import Part from './Part.svelte';
  import Picked from './Picked.svelte';
  import { maxName } from './plan';
  import VolumeRow from './VolumeRow.svelte';
  import ZonesDialog from './ZonesDialog.svelte';

  let { form, onclose }: { form: SceneForm; onclose: () => void } = $props();

  const defaultVolume = 30;
  const start = untrack(() => form.scene ?? form.draft);

  let name = $state(untrack(() => form.scene?.name ?? ''));
  let icon = $state<IconName>(
    untrack(() => (form.scene && form.scene.icon in icons ? (form.scene.icon as IconName) : 'Living')),
  );
  let content = $state.raw<Content | null>(
    start?.item
      ? { item: start.item, title: start.itemName ?? '', missing: untrack(() => form.scene?.missing) }
      : null,
  );
  let shuffle = $state(start?.item?.shuffle ?? false);
  let zones = $state.raw<SceneZone[]>(start?.zones ?? []);
  let problem = $state.raw(
    untrack(() => ({ field: form.draft?.problem ? 'content' : '', text: form.draft?.problem ?? '' })),
  );
  let busy = $state(false);
  /** What the dialog above the form asks for. */
  let choosing = $state<'content' | 'zones' | null>(null);
  let nameField = $state<HTMLInputElement>();
  const here = mounted();

  const input = $derived<SceneInput>({
    name: name.trim(),
    icon,
    zones,
    item: content?.item && {
      ...content.item,
      shuffle: (hasOrder(content.item) && shuffle) || undefined,
    },
  });
  const before = untrack(() => JSON.stringify(input));
  // What was captured isn't saved anywhere yet.
  const changed = $derived(!!form.draft || JSON.stringify(input) !== before);

  /** Zones that are gone at the moment stay in the scene. */
  const shown = $derived(
    house.sort(zones.map((zone) => zone.zoneId)).flatMap((id) => {
      const zone = zones.find(({ zoneId }) => zoneId === id);
      return zone ? [zone] : [];
    }),
  );
  const problemAt = (field: string) => (problem.field === field ? problem.text : '');

  function pick(picked: Content | null) {
    choosing = null;
    content = picked;
    problem = { field: '', text: '' };
  }

  type Way = 'set' | 'keep' | 'off';
  const wayOf = ({ off, volume }: SceneZone): Way => (off ? 'off' : volume === undefined ? 'keep' : 'set');
  const hasVolume = (id: string) => !!house.zone(id)?.features.includes('volume');
  const volumeOf = (id: string) => house.zone(id)?.volume ?? defaultVolume;
  const ways = (id: string) => [
    ...(hasVolume(id) ? [{ value: 'set' as const, label: 'Set volume' }] : []),
    { value: 'keep' as const, label: hasVolume(id) ? 'Keep volume' : 'Use' },
    { value: 'off' as const, label: 'Turn off' },
  ];

  function change(zone: SceneZone) {
    problem = { field: '', text: '' };
    zones = zones.map((old) => (old.zoneId === zone.zoneId ? zone : old));
  }

  function setWay({ zoneId }: SceneZone, way: Way) {
    change({
      zoneId,
      off: way === 'off' || undefined,
      volume: way === 'set' ? volumeOf(zoneId) : undefined,
    });
  }

  /** Keeps what was set for the zones that stay, and those that the dialog doesn't offer: gone, or without music. */
  function pickZones(ids: string[]) {
    choosing = null;
    problem = { field: '', text: '' };
    const old = zones.filter(({ zoneId }) => ids.includes(zoneId) || !house.zone(zoneId)?.music);
    const added = ids.filter((id) => !old.some(({ zoneId }) => zoneId === id));
    zones = [
      ...old,
      ...added.map((zoneId) => ({ zoneId, volume: hasVolume(zoneId) ? volumeOf(zoneId) : undefined })),
    ];
  }

  function check(): typeof problem | null {
    if (!input.name) return { field: 'name', text: 'Enter a name.' };
    if (content?.missing) return { field: 'content', text: 'This was deleted. Choose something else.' };
    if (!zones.length) return { field: 'zones', text: 'Choose at least one zone.' };
    if (content && zones.every((zone) => zone.off)) {
      return { field: 'zones', text: 'Choose a zone to play in.' };
    }
    if (!content && zones.every((zone) => wayOf(zone) === 'keep')) {
      return { field: 'zones', text: 'Choose a volume, or something to play.' };
    }
    const on = shown.filter((zone) => !zone.off).map((zone) => zone.zoneId);
    const text = misfit(content, on);
    return text ? { field: 'zones', text } : null;
  }

  async function save() {
    problem = check() ?? { field: '', text: '' };
    if (problem.field === 'name') nameField?.focus();
    if (problem.text) return;
    busy = true;
    try {
      const create = () => call(api.POST('/api/v1/scenes', { body: input }));
      const id = form.scene?.id;
      await (id
        ? saveOr(() => call(api.PUT('/api/v1/scenes/{id}', { params: { path: { id } }, body: input })), create)
        : create());
      if (here()) onclose();
      if (router.path !== '/scenes') toasts.show('Scene saved');
    } catch (error) {
      const text = (error as Error).message;
      problem = { field: /deleted\. Choose something/.test(text) ? 'content' : 'zones', text };
    } finally {
      busy = false;
    }
  }
</script>

<Editor
  title={form.scene ? 'Edit scene' : 'New scene'}
  action="Save scene"
  {busy}
  {changed}
  onsave={save}
  {onclose}
>
  <Field
    label="Name"
    maxlength={maxName}
    problem={problemAt('name')}
    bind:value={name}
    bind:element={nameField}
    oninput={() => (problem = { field: '', text: '' })}
  />

  <ContentPart
    {content}
    problem={problemAt('content')}
    onclick={() => (choosing = 'content')}
    onremove={() => pick(null)}
  />
  {#if hasOrder(content?.item)}
    <Switch label="Shuffle" on={shuffle} onchange={async (on) => (shuffle = on)} />
  {/if}

  <Part label="Zones" problem={problemAt('zones')}>
    <Picked
      action="Choose zones"
      title={house.title(shown.map((zone) => zone.zoneId))}
      onclick={() => (choosing = 'zones')}
    />
    {#if shown.length}
      <ul aria-label="Zones">
        {#each shown as zone (zone.zoneId)}
          {const zoneName = $derived(house.name(zone.zoneId))}
          <li>
            <div class="zone">
              <strong dir="auto">{zoneName}</strong>
              <Select
                label={isolated(zoneName)}
                bare
                value={wayOf(zone)}
                options={ways(zone.zoneId)}
                onchange={(way) => setWay(zone, way)}
              />
            </div>
            {#if zone.volume !== undefined && !zone.off}
              <VolumeRow
                label={`Volume of ${isolated(zoneName)}`}
                value={zone.volume}
                onchange={(volume) => change({ zoneId: zone.zoneId, volume })}
              />
            {/if}
          </li>
        {/each}
      </ul>
    {/if}
  </Part>

  <Part label="Icon"><IconPicker bind:value={icon} all /></Part>
</Editor>

{#if choosing === 'content'}
  <ContentPicker onpick={pick} onclose={() => (choosing = null)} />
{:else if choosing}
  <ZonesDialog
    zoneIds={shown.map((zone) => zone.zoneId)}
    onpick={pickZones}
    onclose={() => (choosing = null)}
  />
{/if}

<style>
  ul {
    display: flex;
    flex-direction: column;
    gap: 6px;
    margin: 4px 0 0;
    padding: 0;
    list-style: none;
  }

  li {
    padding: 4px 6px 4px 14px;
    border-radius: 12px;
    background: var(--card);
  }

  .zone {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
  }

  strong {
    min-width: 0;
    overflow-wrap: anywhere;
  }

  li > :global(div:last-child:not(.zone)) {
    padding-right: 10px;
  }
</style>
