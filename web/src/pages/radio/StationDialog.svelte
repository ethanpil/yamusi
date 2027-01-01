<script lang="ts">
  // Adds a station by its address, or changes a saved one.
  import { onDestroy, untrack } from 'svelte';
  import { api, call, withConflicts } from '$lib/api/client';
  import type { Station } from '$lib/api/types';
  import { questions } from '$lib/questions.svelte';
  import Button from '$lib/ui/Button.svelte';
  import Dialog from '$lib/ui/Dialog.svelte';
  import Field from '../settings/Field.svelte';

  interface Props {
    /** The one to change. Leave it out for a new one. */
    station?: Station;
    onclose: () => void;
  }

  let { station, onclose }: Props = $props();
  const id = $props.id();
  let url = $state(untrack(() => station?.url ?? ''));
  let name = $state(untrack(() => station?.name ?? ''));
  let problem = $state({ url: '', name: '' });
  let busy = $state(false);
  let field = $state<HTMLInputElement>();
  let nameField = $state<HTMLInputElement>();
  const request = new AbortController();

  // The server stops to wait for the station, too.
  onDestroy(() => request.abort());

  async function save(event: SubmitEvent) {
    event.preventDefault();
    if (busy) return;
    const { signal } = request;
    const body = { url: url.trim(), name: name.trim() };
    problem = {
      url: body.url ? '' : 'Enter the address.',
      name: body.name || !station ? '' : 'Enter a name.',
    };
    if (problem.url || problem.name) {
      (problem.url ? field : nameField)?.focus();
      return;
    }
    busy = true;
    try {
      const { done } = await withConflicts(
        (resolve) =>
          call(
            station
              ? api.PUT('/api/v1/stations/{id}', {
                  params: { path: { id: station.id } },
                  body: { ...body, resolve },
                  signal,
                })
              : api.POST('/api/v1/stations', { body: { ...body, resolve }, signal }),
          ),
        questions.ask,
      );
      if (done) onclose();
    } catch (error) {
      if (signal.aborted) return;
      problem = { url: (error as Error).message, name: '' };
      field?.focus();
    } finally {
      busy = false;
    }
  }
</script>

<Dialog open title={station ? 'Edit station' : 'Add station'} {onclose}>
  <form {id} onsubmit={save} novalidate>
    <Field
      label="Address"
      dir="ltr"
      inputmode="url"
      autocapitalize="off"
      spellcheck="false"
      maxlength={4000}
      readonly={busy}
      problem={problem.url}
      bind:value={url}
      bind:element={field}
      oninput={() => (problem.url = '')}
    />
    <Field
      label={station ? 'Name' : 'Name (optional)'}
      maxlength={200}
      readonly={busy}
      problem={problem.name}
      bind:value={name}
      bind:element={nameField}
      oninput={() => (problem.name = '')}
    />
    <!-- Slow stations take up to 15 seconds. -->
    <div class="wait" role="status">
      {#if busy}<span>Connecting…</span><div class="rail"></div>{/if}
    </div>
  </form>
  {#snippet actions()}
    <Button variant="primary" type="submit" form={id} {busy}>Save station</Button>
    <Button variant="plain" onclick={onclose}>Cancel</Button>
  {/snippet}
</Dialog>

<style>
  form {
    display: flex;
    flex-direction: column;
    gap: 14px;
  }

  .wait {
    min-height: 32px;
  }

  .rail {
    height: 4px;
    margin-top: 4px;
    overflow: hidden;
    border-radius: 2px;
    background: var(--raised);
  }

  .rail::before {
    content: '';
    display: block;
    width: 35%;
    height: 100%;
    border-radius: 2px;
    background: var(--accent-text);
    animation: slide 1.2s ease-in-out infinite alternate;
  }

  @keyframes slide {
    to {
      transform: translateX(186%);
    }
  }
</style>
