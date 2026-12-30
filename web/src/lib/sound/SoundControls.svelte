<script lang="ts">
  // Every sound setting that a zone has, as the server lists them.
  import { untrack } from 'svelte';
  import { api, call } from '$lib/api/client';
  import type { SoundControl } from '$lib/api/types';
  import { latest } from '$lib/latest';
  import { resource } from '$lib/resource.svelte';
  import { toasts } from '$lib/toasts.svelte';
  import Loaded from '$lib/ui/Loaded.svelte';
  import Select from '$lib/ui/Select.svelte';
  import Slider from '$lib/ui/Slider.svelte';
  import Switch from '$lib/ui/Switch.svelte';
  import { spoken, type SoundValue } from './words';

  interface Props {
    zoneId: string;
    /** The zone's soundVersion. Another one means that something changed, also by the remote. */
    version: number;
  }

  let { zoneId, version }: Props = $props();
  const id = $derived(zoneId);

  const sound = resource(
    () => call(api.GET('/api/v1/zones/{id}/sound', { params: { path: { id } } })),
    [],
  );
  let seen = untrack(() => version); // What resource loads first.
  $effect(() => {
    if (version === seen) return;
    seen = version;
    void untrack(sound.load);
  });

  /** What the person chose, until the receiver confirms it. */
  let chosen = $state<Record<string, SoundValue>>({});
  const queue = latest();

  const valueOf = (control: SoundControl) => chosen[control.id] ?? (control.value as SoundValue);

  /** Sliders call it for every step. */
  function set(control: string, value: SoundValue) {
    chosen[control] = value;
    queue(control, async () => {
      try {
        const params = { path: { id, control } };
        await call(api.PUT('/api/v1/zones/{id}/sound/{control}', { params, body: { value } }));
      } catch (error) {
        toasts.error(error);
      }
      await sound.load();
      if (chosen[control] === value) delete chosen[control];
    });
  }
</script>

<Loaded resource={sound}>
  {#snippet children({ controls })}
    <ul>
      {#each controls as control (control.id)}
        {const value = $derived(valueOf(control))}
        <li>
          {#if control.kind === 'switch'}
            <Switch
              label={control.name}
              on={value === true}
              disabled={control.disabled}
              onchange={async (on) => set(control.id, on)}
            />
          {:else if control.kind === 'choice'}
            <div class="choice">
              <Select
                label={control.name}
                value={String(value)}
                options={control.options.map((option) => ({ value: option.id, label: option.name }))}
                disabled={control.disabled}
                onchange={(option) => set(control.id, option)}
              />
            </div>
          {:else}
            <div class={['slider', { off: control.disabled }]}>
              <strong>{control.name}</strong><output>{spoken(control, Number(value))}</output>
              <Slider
                label={control.name}
                min={control.min}
                max={control.max}
                step={control.step || 1}
                value={Number(value)}
                valueText={spoken(control, Number(value))}
                disabled={control.disabled}
                oninput={(next) => set(control.id, next)}
                onchange={(next) => set(control.id, next)}
              />
            </div>
          {/if}
        </li>
      {/each}
    </ul>
  {/snippet}
</Loaded>

<style>
  ul {
    display: flex;
    flex-direction: column;
    gap: 8px;
    margin: 0;
    padding: 0;
    list-style: none;
  }

  li {
    padding: 4px 14px;
    border-radius: var(--radius);
    background: var(--card);
  }

  .choice {
    display: flex;
    align-items: center;
    min-height: 52px;
  }

  .choice > :global(label) {
    flex: 1;
    justify-content: space-between;
    min-width: 0;
  }

  .choice :global(label > span) {
    color: inherit;
    font-size: inherit;
    font-weight: var(--bold);
  }

  .choice :global(label > div) {
    min-width: 0;
  }

  .choice :global(select) {
    width: 100%;
    text-overflow: ellipsis;
  }

  .slider {
    display: grid;
    grid-template-columns: 1fr auto;
    padding-top: 8px;
  }

  .slider :global(input) {
    grid-column: 1 / -1;
  }

  output {
    font-variant-numeric: tabular-nums;
  }

  .off output {
    opacity: 0.6;
  }
</style>
