<script lang="ts">
  // The inputs and presets that the selected zones can play, or all of them if none is selected.
  import { isolated } from '$lib/bidi';
  import { actions } from '$lib/actions.svelte';
  import type { Input, Receiver } from '$lib/api/types';
  import { house } from '$lib/house.svelte';
  import { selection } from '$lib/selection.svelte';
  import EmptyState from '$lib/ui/EmptyState.svelte';
  import { inputIcon } from './inputs';
  import Presets from './Presets.svelte';
  import Tile from './Tile.svelte';
  import Tiles from './Tiles.svelte';

  interface Props {
    /** Runs when something was chosen. */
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

  /** A receiver that would have inputs here if it answered. */
  const offline = $derived(
    house.receivers.find(
      ({ online, zones }) =>
        !online && (!selection.ids.length || zones.some((zone) => selection.has(zone.id))),
    ),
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
    <h2 class={{ 'visually-hidden': receivers.length < 2 }}>{receiver.name}</h2>
    <Tiles label="Inputs">
      {#each inputs as input (input.id)}
        <li>
          <Tile
            icon={inputIcon(input)}
            title={input.name}
            on={isOn(receiver, input)}
            onclick={() => play(receiver, input)}
          />
        </li>
      {/each}
    </Tiles>
    <Presets
      receiverId={receiver.id}
      tuner={inputs.some((input) => input.id === 'tuner')}
      network={inputs.some((input) => input.network)}
      {onplay}
    />
  </section>
{:else}
  {#if house.loaded}
    <EmptyState text={offline ? `${isolated(offline.name)} is offline` : 'No inputs here'} />
  {/if}
{/each}

<style>
  section + section {
    margin-top: 28px;
  }

  h2 {
    margin-bottom: 10px;
  }
</style>
