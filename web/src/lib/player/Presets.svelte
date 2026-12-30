<script lang="ts">
  // What a receiver remembers: stations of its tuner, and what it plays from the network.
  import { actions } from '$lib/actions.svelte';
  import { api, call } from '$lib/api/client';
  import type { Stream } from '$lib/api/types';
  import { resource } from '$lib/resource.svelte';
  import { router } from '$lib/router.svelte';
  import { selection } from '$lib/selection.svelte';
  import Button from '$lib/ui/Button.svelte';
  import { glyphs } from '$lib/ui/glyphs';
  import { inputIcon } from './inputs';
  import { playedBy, sameBand, type ReceiverPreset, type TunerPreset } from './presets';
  import { tunedTo } from './tuner';
  import StorePreset from './StorePreset.svelte';
  import Tile from './Tile.svelte';
  import Tiles from './Tiles.svelte';

  interface Props {
    receiverId: string;
    /** Which presets to show. With those of the network, it's a part of what a receiver has. */
    tuner?: boolean;
    network?: boolean;
    /** Runs when a preset was chosen. */
    onplay?: () => void;
  }

  let { receiverId, tuner = false, network = false, onplay }: Props = $props();

  // Zones come and go in the selection, and the lists only depend on the receiver.
  const id = $derived(receiverId);
  const hasTuner = $derived(tuner);
  const hasNetwork = $derived(network);
  const params = $derived({ path: { id } });
  const tuned = resource(
    async () => (hasTuner ? call(api.GET('/api/v1/receivers/{id}/tuner', { params })) : null),
    ['presets'],
  );
  const stored = resource(
    async () => (hasNetwork ? call(api.GET('/api/v1/receivers/{id}/presets', { params })) : null),
    ['presets'],
  );

  const radio = $derived(hasTuner ? playedBy(id, 'tuner') : undefined);
  const other = $derived(hasNetwork ? playedBy(id, 'network') : undefined);
  let saving = $state<'tuner' | 'network' | null>(null);

  const stations = $derived(tuned.data?.presets ?? []);
  const items = $derived(stored.data?.items ?? []);
  /** Also without a good signal, because people may still want a weak station. */
  const canSaveRadio = $derived.by(() => {
    const now = radio?.tuner;
    return !!now && !now.searching && !!(now.frequency || now.tuned) && !!tuned.data?.presetCount;
  });
  const canSaveOther = $derived(!!other && !!stored.data?.count);

  function heard(stream: Stream | undefined): stream is Stream {
    return !!stream && selection.ids.length > 0 && selection.ids.every((id) => stream.zoneIds.includes(id));
  }

  const isTuned = (preset: TunerPreset) =>
    heard(radio) && radio.tuner?.preset === preset.number && sameBand(preset, radio.tuner.band);
  /** Without the unit, because tiles are narrow. */
  const nameOf = (preset: TunerPreset) =>
    preset.name === tunedTo(preset) ? preset.name.replace(/ [kM]Hz$/, '') : preset.name;
  // Receivers don't say which preset they play.
  const isOn = (preset: ReceiverPreset) =>
    heard(other) && other.now.input === preset.input && other.now.title === preset.name;

  function play(kind: 'tuner' | 'preset', preset: TunerPreset | ReceiverPreset) {
    onplay?.();
    void actions.play({ kind, id: preset.id, title: preset.name, receiverId: id });
  }
</script>

{#if tuned.data || items.length || canSaveOther}
  <header>
    <svelte:element this={network ? 'h3' : 'h2'}>Presets</svelte:element>
    <div>
      {#if tuner && network}
        <Button onclick={() => router.go(`/radio/tuner?receiver=${encodeURIComponent(id)}`)}>Open tuner</Button>
      {/if}
      {#if canSaveRadio || canSaveOther}
        <Button onclick={() => (saving = canSaveRadio ? 'tuner' : 'network')}>Save preset</Button>
      {/if}
    </div>
  </header>
  <Tiles label="Presets">
    {#each stations as preset (preset.id)}
      <li>
        <Tile
          icon={glyphs.radio}
          title={nameOf(preset)}
          detail={network ? 'Tuner' : undefined}
          on={isTuned(preset)}
          onclick={() => play('tuner', preset)}
        />
      </li>
    {/each}
    {#each items as preset (preset.id)}
      <li>
        <Tile
          icon={inputIcon({ id: preset.input, network: true })}
          title={preset.name}
          detail={preset.inputName}
          on={isOn(preset)}
          onclick={() => play('preset', preset)}
        />
      </li>
    {/each}
  </Tiles>
{/if}

{#if saving === 'tuner' && radio?.tuner && tuned.data}
  {const { band } = $derived(radio.tuner)}
  <StorePreset
    {receiverId}
    source="tuner"
    title={radio.now.title}
    count={tuned.data.presetCount}
    taken={stations.filter((preset) => sameBand(preset, band))}
    onclose={() => (saving = null)}
  />
{:else if saving === 'network' && other && stored.data}
  <StorePreset
    {receiverId}
    source="network"
    title={other.now.title}
    count={stored.data.count}
    taken={items}
    onclose={() => (saving = null)}
  />
{/if}

<style>
  header {
    display: flex;
    align-items: center;
    justify-content: space-between;
    min-height: var(--tap);
    margin: 14px 0 8px;
  }

  header div {
    display: flex;
    gap: 8px;
  }

  h2,
  h3 {
    font-size: 18px;
    font-weight: var(--heavy);
  }
</style>
