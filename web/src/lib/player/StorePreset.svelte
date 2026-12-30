<script lang="ts">
  // Stores what a receiver plays now under one of its numbers.
  import { untrack } from 'svelte';
  import { api, call } from '$lib/api/client';
  import { toasts } from '$lib/toasts.svelte';
  import Button from '$lib/ui/Button.svelte';
  import Dialog from '$lib/ui/Dialog.svelte';
  import Select from '$lib/ui/Select.svelte';

  interface Props {
    receiverId: string;
    source: 'tuner' | 'network';
    /** What plays. */
    title: string;
    /** How many numbers there are. */
    count: number;
    taken: { number: number; name: string }[];
    onclose: () => void;
  }

  let { receiverId, source, title, count, taken, onclose }: Props = $props();

  const names = $derived(new Map(taken.map((preset) => [preset.number, preset.name])));
  const slots = $derived(Array.from({ length: count }, (_, i) => i + 1));
  let number = $state(untrack(() => slots.find((slot) => !names.has(slot)) ?? 1));
  let problem = $state('');
  let busy = $state(false);

  async function save() {
    busy = true;
    problem = '';
    const params = { path: { id: receiverId, number } };
    try {
      await call(
        source === 'tuner'
          ? api.PUT('/api/v1/receivers/{id}/tuner/presets/{number}', { params })
          : api.PUT('/api/v1/receivers/{id}/presets/{number}', { params }),
      );
      toasts.show('Preset saved');
      onclose();
    } catch (error) {
      problem = (error as Error).message;
    } finally {
      busy = false;
    }
  }
</script>

<Dialog open title="Save preset" {onclose}>
  <p>{title}</p>
  <Select
    label="Number"
    value={String(number)}
    options={slots.map((slot) => ({ value: String(slot), label: `${slot} · ${names.get(slot) ?? 'Empty'}` }))}
    onchange={(value) => (number = Number(value))}
  />
  <p class="problem" role="alert">{problem}</p>
  {#snippet actions()}
    <Button variant="primary" {busy} onclick={save}>
      {names.has(number) ? 'Replace preset' : 'Save preset'}
    </Button>
    <Button variant="plain" onclick={onclose}>Cancel</Button>
  {/snippet}
</Dialog>

<style>
  p {
    margin-bottom: 10px;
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
