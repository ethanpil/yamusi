<script lang="ts">
  import { actions } from '$lib/actions.svelte';
  import type { components } from '$lib/api/schema';
  import { detailOf } from '$lib/house.svelte';
  import Presets from '$lib/player/Presets.svelte';
  import { playedBy } from '$lib/player/presets';
  import { frequency, parseFrequency, ranges, reception, tunedTo } from '$lib/player/tuner';
  import TunerButtons from '$lib/player/TunerButtons.svelte';
  import { selection } from '$lib/selection.svelte';
  import Button from '$lib/ui/Button.svelte';

  type Tuner = components['schemas']['Tuner'];
  type Band = Tuner['bands'][number];

  let { receiverId, tuner }: { receiverId: string; tuner: Tuner } = $props();
  const id = $props.id();

  const stream = $derived(playedBy(receiverId, 'tuner'));
  /** The selected zones that hear it can tune it. The others have to start it first. */
  const heard = $derived(!!stream?.zoneIds.some((zoneId) => selection.has(zoneId)));
  const now = $derived(heard ? stream?.tuner : undefined);
  const range = $derived(ranges(tuner.bands));

  let typed = $state('');
  let problem = $state('');

  function play(band: Band, kHz?: number) {
    return actions.play({
      kind: 'tuner',
      id: [receiverId, band.id, ...(kHz ? [kHz] : [])].join(':'),
      title: kHz ? `${band.name} ${frequency(band.id, kHz)}` : band.name,
      receiverId,
    });
  }

  async function tune(event: SubmitEvent) {
    event.preventDefault();
    const wanted = parseFrequency(typed, tuner.bands);
    const band = tuner.bands.find((band) => band.id === wanted?.band);
    if (!wanted || !band) {
      problem = `Enter ${range}.`;
      return;
    }
    if (await play(band, wanted.frequency)) typed = '';
  }
</script>

<section aria-label="Tuner">
  {#if now && stream}
    <div class="display">
      <h2>{tunedTo(now)}</h2>
      {#if now.station}<strong>{now.station}</strong>{/if}
      {#if detailOf(stream.now)}<p>{detailOf(stream.now)}</p>{/if}
      <p class="muted">{reception(now)}</p>
    </div>
    <TunerButtons {stream} />
  {/if}
  <div class="ways">
    <div class="bands" role="group" aria-label="Band">
      {#each tuner.bands as band (band.id)}
        {const on = $derived(now?.band === band.id)}
        <button type="button" class={{ on }} aria-pressed={on} onclick={() => on || play(band)}>
          {band.name}
        </button>
      {/each}
    </div>
    {#if range}
      <form onsubmit={tune} novalidate>
        <label for={id}>Frequency</label>
        <input
          {id}
          type="text"
          inputmode="decimal"
          autocomplete="off"
          maxlength="12"
          aria-invalid={problem ? true : undefined}
          aria-describedby={`${id}-problem`}
          bind:value={typed}
          oninput={() => (problem = '')}
        />
        <Button type="submit">Tune</Button>
      </form>
    {/if}
  </div>
  <p id={`${id}-problem`} class="problem" role="alert">{problem}</p>
</section>

<Presets {receiverId} tuner />

<style>
  section {
    padding: 18px;
    border-radius: var(--radius-l);
    background: var(--card);
  }

  .display {
    min-height: 112px;
    margin-bottom: 14px;
    text-align: center;
    overflow-wrap: anywhere;
  }

  h2 {
    font-size: 34px;
    font-variant-numeric: tabular-nums;
  }

  strong {
    display: block;
    font-size: var(--size-l);
  }

  .ways {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: center;
    gap: 14px 24px;
  }

  .display ~ .ways {
    margin-top: 22px;
  }

  .bands {
    display: flex;
    gap: 4px;
    padding: 4px;
    border-radius: 26px;
    background: var(--bg);
  }

  .bands button {
    min-width: 72px;
    min-height: var(--tap);
    border: 0;
    border-radius: 22px;
    background: none;
    font-weight: var(--bold);
  }

  @media (hover: hover) {
    .bands button:not(.on):hover {
      background: var(--raised);
    }
  }

  .bands .on {
    background: var(--accent);
    color: var(--on-accent);
    box-shadow: var(--chosen);
  }

  form {
    display: flex;
    align-items: center;
    gap: 8px;
  }

  label {
    font-weight: var(--bold);
  }

  input {
    width: 100px;
    min-height: 48px;
    padding: 0 14px;
    border: 1.5px solid var(--line);
    border-radius: 12px;
    background: var(--panel);
    font-size: 17px;
  }

  .problem {
    margin-top: 10px;
    color: var(--danger);
    text-align: center;
  }

  .problem:empty {
    display: none;
  }
</style>
