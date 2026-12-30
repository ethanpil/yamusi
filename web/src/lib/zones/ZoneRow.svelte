<script lang="ts">
  import { direction, isolated } from '$lib/bidi';
  import type { Zone } from '$lib/api/types';
  import { house } from '$lib/house.svelte';
  import type { Selection } from '$lib/selection.svelte';
  import { glyphs } from '$lib/ui/glyphs';
  import Icon from '$lib/ui/Icon.svelte';
  import ZoneVolume from './ZoneVolume.svelte';

  interface Props {
    zone: Zone;
    selection: Selection;
    /** Shows the volume while the zone is selected. */
    volume: boolean;
    /** Opens the sound settings. */
    onsound?: () => void;
  }

  let { zone, selection, volume, onsound }: Props = $props();
  const on = $derived(selection.has(zone.id));
  const says = $derived(house.says(zone));
  let name = $state<HTMLButtonElement>();

  function toggle() {
    selection.toggle(zone.id);
    // Without a selection there is no + either, so keyboards go on from the name.
    if (!selection.canToggle(zone.id)) name?.focus();
  }
</script>

<div class={['zone', { on }]}>
  <div class="top">
    <button
      bind:this={name}
      type="button"
      class="name"
      aria-pressed={on}
      disabled={!selection.canPick([zone.id])}
      onclick={() => selection.pick([zone.id])}
    >
      <strong dir="auto">{zone.name}</strong>
      <span class="says" title={says.map((part, i) => (i % 2 ? isolated(part) : part)).join('')}>
        {#each says as part, i (i)}{#if i % 2}<span class="clip" dir={direction(part)}>{part}</span>{:else}{part}{/if}{/each}
      </span>
    </button>
    {#if on && onsound && zone.soundVersion}
      <button
        type="button"
        class="more sound arriving"
        aria-label={`Sound in ${isolated(house.name(zone.id))}`}
        title="Sound"
        onclick={onsound}
      >
        <Icon d={glyphs.sound} size={22} stroke={2.2} />
      </button>
    {/if}
    {#if selection.canToggle(zone.id)}
      <button
        type="button"
        class="more"
        aria-label={`${on ? 'Remove' : 'Add'} ${isolated(house.name(zone.id))}`}
        title={on ? 'Remove' : 'Add'}
        onclick={toggle}
      >
        <Icon d={on ? glyphs.check : glyphs.plus} size={24} stroke={2.4} />
      </button>
    {/if}
  </div>
  {#if on && volume}<div class="arriving"><ZoneVolume {zone} /></div>{/if}
</div>

<style>
  .zone {
    margin-left: 26px;
    border-radius: 12px;
    background: var(--card);
  }

  .on {
    background: var(--accent);
    color: var(--on-accent);
    --slider: var(--on-accent);
    --rail: var(--accent-rail);
    --focus: var(--on-accent);
  }

  .top {
    display: flex;
    align-items: center;
  }

  button {
    border: 0;
    border-radius: 12px;
    background: none;
  }

  button:focus-visible {
    outline-offset: -3px;
  }

  .name {
    flex: 1;
    min-width: 0;
    min-height: 52px;
    padding: 5px 12px;
    text-align: left;
    line-height: 1.2;
    overflow-wrap: anywhere;
  }

  /* Always one line, so that a new song never moves the rows below. */
  .says {
    display: flex;
    white-space: pre;
    color: var(--muted);
    font-size: var(--size-s);
    line-height: 1.3;
  }

  .says span {
    flex: 0 1 auto;
    white-space: pre;
  }

  /* Who else hears it gives way to the song, but never all of it. See Line for the factor. */
  .says span:not(:first-child, :only-child) {
    flex-shrink: 1000000;
    min-width: 3em;
  }

  .on .says {
    color: inherit;
  }

  .more {
    flex: none;
    display: grid;
    place-items: center;
    width: 52px;
    height: 52px;
    padding: 0;
  }

  .sound {
    width: var(--tap);
  }

  @media (hover: hover) {
    .zone:not(.on) button:hover:enabled {
      background: var(--raised);
    }
  }
</style>
