<script lang="ts">
  // Everything that people can set for a zone. Each change is saved at once.
  import { isolated } from '$lib/bidi';
  import { api, call } from '$lib/api/client';
  import type { Zone, ZonePatch } from '$lib/api/types';
  import { toasts } from '$lib/toasts.svelte';
  import Slider from '$lib/ui/Slider.svelte';
  import Field from './Field.svelte';
  import Switch from '$lib/ui/Switch.svelte';

  let { zone }: { zone: Zone } = $props();

  /** What the person types, or null while the field shows the saved name. */
  let typed = $state<string | null>(null);
  /** What the sliders show while they move. */
  let sliding = $state<{ maxVolume?: number; announceVolume?: number }>({});

  const max = $derived(sliding.maxVolume ?? zone.maxVolume);
  const announce = $derived(sliding.announceVolume ?? zone.announceVolume);

  async function save(change: ZonePatch): Promise<boolean> {
    const params = { path: { id: zone.id } };
    try {
      await call(api.PATCH('/api/v1/zones/{id}', { params, body: change }));
      return true;
    } catch (error) {
      toasts.error(error);
      return false;
    }
  }

  async function rename() {
    const sent = typed;
    const name = sent?.trim();
    if (name !== undefined && name !== zone.name) {
      if (!(await save({ name }))) return; // The name stays in the field for another try.
      toasts.show('Zone renamed');
    }
    if (typed === sent) typed = null; // Otherwise, the person is typing again.
  }

  async function slide(change: typeof sliding) {
    await save(change);
    sliding = {};
  }
</script>

<section aria-label={zone.name}>
  <Field
    label="Name"
    maxlength={60}
    bind:value={() => typed ?? zone.name, (text) => (typed = text)}
    onblur={rename}
    onkeydown={(event) => event.key === 'Enter' && event.currentTarget.blur()}
  />
  {#if zone.features.includes('volume')}
    <div class="volume">
      <strong>Maximum volume</strong><output>{max}</output>
      <Slider
        label={`Maximum volume of ${isolated(zone.name)}`}
        min={1}
        value={max}
        oninput={(maxVolume) => (sliding = { maxVolume })}
        onchange={(maxVolume) => slide({ maxVolume })}
      />
    </div>
  {/if}
  {#if zone.music}
    {#if zone.features.includes('volume')}
      <div class="volume">
        <strong>Announcement volume</strong><output>{announce}</output>
        <Slider
          label={`Announcement volume of ${isolated(zone.name)}`}
          min={1}
          value={announce}
          disabled={zone.doNotDisturb}
          oninput={(announceVolume) => (sliding = { announceVolume })}
          onchange={(announceVolume) => slide({ announceVolume })}
        />
      </div>
    {/if}
    <Switch
      label="Do not disturb"
      detail="Skips announcements"
      on={zone.doNotDisturb}
      onchange={(doNotDisturb) => save({ doNotDisturb })}
    />
  {/if}
</section>

<style>
  section {
    display: flex;
    flex-direction: column;
    gap: 14px;
    padding: 14px 16px 12px;
    border-radius: var(--radius);
    background: var(--card);
  }

  .volume {
    display: grid;
    grid-template-columns: 1fr auto;
  }

  .volume :global(input) {
    grid-column: 1 / -1;
  }

  output {
    font-variant-numeric: tabular-nums;
  }
</style>
