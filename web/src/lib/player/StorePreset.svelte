<script lang="ts" module>
  /** Something that plays, and the numbers where it can go. */
  export interface Source {
    id: 'tuner' | 'network';
    /** What plays. */
    title: string;
    /** How many numbers there are. */
    count: number;
    taken: { number: number; name: string }[];
  }
</script>

<script lang="ts">
  // Stores what a receiver plays now under one of its numbers.
  import { untrack } from 'svelte';
  import { api, call } from '$lib/api/client';
  import { facts } from '$lib/format';
  import { mounted } from '$lib/mounted';
  import { toasts } from '$lib/toasts.svelte';
  import Button from '$lib/ui/Button.svelte';
  import Dialog from '$lib/ui/Dialog.svelte';
  import Select from '$lib/ui/Select.svelte';

  interface Props {
    receiverId: string;
    /** At least one. With more, people choose. */
    sources: Source[];
    onclose: () => void;
  }

  let { receiverId, sources, onclose }: Props = $props();

  let id = $state(untrack(() => sources[0]?.id));
  const source = $derived(sources.find((source) => source.id === id));
  const names = $derived(new Map(source?.taken.map((preset) => [preset.number, preset.name])));
  const slots = $derived(Array.from({ length: source?.count ?? 0 }, (_, i) => i + 1));
  let number = $state(untrack(firstFree));
  let problem = $state('');
  let busy = $state(false);
  const here = mounted();

  function firstFree(): number {
    return slots.find((slot) => !names.has(slot)) ?? 1;
  }

  function choose(next: Source['id']) {
    id = next;
    number = firstFree();
  }

  async function save() {
    busy = true;
    problem = '';
    const params = { path: { id: receiverId, number } };
    try {
      await call(
        id === 'tuner'
          ? api.PUT('/api/v1/receivers/{id}/tuner/presets/{number}', { params })
          : api.PUT('/api/v1/receivers/{id}/presets/{number}', { params }),
      );
      toasts.show('Preset saved');
      if (here()) onclose();
    } catch (error) {
      problem = (error as Error).message;
    } finally {
      busy = false;
    }
  }
</script>

<Dialog open title="Save preset" {onclose}>
  <div>
    {#if sources.length > 1}
      <Select
        label="Station"
        value={id ?? ''}
        options={sources.map(({ id, title }) => ({
          value: id,
          label: facts(title, id === 'tuner' && 'Tuner'), // Both can play the same station.
        }))}
        onchange={(value) => choose(value as Source['id'])}
      />
    {:else}
      <p dir="auto">{source?.title}</p>
    {/if}
    <Select
      label="Number"
      value={String(number)}
      options={slots.map((slot) => ({ value: String(slot), label: facts(slot, names.get(slot) ?? 'Empty') }))}
      onchange={(value) => (number = Number(value))}
    />
  </div>
  <p class="problem" role="alert">{problem}</p>
  {#snippet actions()}
    <Button variant="primary" {busy} onclick={save}>
      {names.has(number) ? 'Replace preset' : 'Save preset'}
    </Button>
    <Button variant="plain" onclick={onclose}>Cancel</Button>
  {/snippet}
</Dialog>

<style>
  div {
    display: flex;
    flex-direction: column;
    gap: 10px;
  }

  /* Names can be long. */
  div :global(label > div) {
    min-width: 0;
  }

  div :global(select) {
    width: 100%;
    text-overflow: ellipsis;
  }

  p {
    overflow-wrap: anywhere;
  }

  .problem {
    margin: 10px 0 0;
    color: var(--danger);
  }

  .problem:empty {
    display: none;
  }
</style>
