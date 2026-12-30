<script lang="ts">
  // The inputs that the selected zones can play, or all of them if none is selected.
  import { actions } from '$lib/actions.svelte';
  import type { Input, Receiver } from '$lib/api/types';
  import { house } from '$lib/house.svelte';
  import { selection } from '$lib/selection.svelte';
  import EmptyState from '$lib/ui/EmptyState.svelte';
  import { glyphs } from '$lib/ui/glyphs';
  import Icon from '$lib/ui/Icon.svelte';
  import { inputIcon } from './inputs';

  interface Props {
    /** Runs when an input was chosen. */
    onplay?: () => void;
  }

  let { onplay }: Props = $props();

  /** Yamusi's own music. The library is the way to play it. */
  const own = 'server';

  const receivers = $derived(
    house.receivers
      .map((receiver) => ({ receiver, inputs: inputsOf(receiver) }))
      .filter(({ inputs }) => inputs.length),
  );

  /** What at least one of the zones can play. Sockets come first, then what comes by network. */
  function inputsOf(receiver: Receiver): Input[] {
    const found = new Map<string, Input>();
    if (!receiver.online) return [];
    for (const zone of receiver.zones) {
      if (selection.ids.length ? !selection.has(zone.id) : !zone.music) continue;
      for (const input of zone.inputs) if (input.id !== own) found.set(input.id, input);
    }
    return [...found.values()].sort((a, b) => Number(a.network) - Number(b.network));
  }

  /** Whether all selected zones of the receiver play it now. */
  function isOn(receiver: Receiver, input: Input): boolean {
    const zones = receiver.zones.filter((zone) => selection.has(zone.id));
    return zones.length > 0 && zones.every((zone) => zone.power && zone.input === input.id);
  }

  function play(receiver: Receiver, input: Input) {
    onplay?.();
    void actions.input(input, receiver.id);
  }
</script>

{#each receivers as { receiver, inputs } (receiver.id)}
  <section aria-label={receiver.name}>
    {#if receivers.length > 1}<h2>{receiver.name}</h2>{/if}
    <ul>
      {#each inputs as input (input.id)}
        {const on = $derived(isOn(receiver, input))}
        <li>
          <button type="button" class={{ on }} aria-pressed={on} onclick={() => play(receiver, input)}>
            <Icon d={inputIcon(input)} size={24} />
            <span>{input.name}</span>
            {#if on}<Icon d={glyphs.check} size={20} stroke={2.4} />{/if}
          </button>
        </li>
      {/each}
    </ul>
  </section>
{:else}
  <EmptyState text="No inputs here" />
{/each}

<style>
  section + section {
    margin-top: 24px;
  }

  h2 {
    margin-bottom: 10px;
  }

  ul {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(150px, 1fr));
    gap: 8px;
    margin: 0;
    padding: 0;
    list-style: none;
  }

  button {
    display: flex;
    align-items: center;
    gap: 10px;
    width: 100%;
    min-height: 56px;
    padding: 6px 12px;
    border: 0;
    border-radius: var(--radius);
    background: var(--card);
    font-weight: var(--bold);
    text-align: left;
  }

  @media (hover: hover) {
    button:hover {
      background: var(--raised);
    }
  }

  button :global(svg) {
    flex: none;
  }

  span {
    flex: 1;
    min-width: 0;
    overflow-wrap: anywhere;
  }

  .on,
  .on:hover {
    background: var(--accent);
    color: var(--on-accent);
  }
</style>
