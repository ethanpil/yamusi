<script lang="ts">
  // What the scan does, with a button to start or stop it.
  import { api, call } from '$lib/api/client';
  import type { ScanProgress } from '$lib/api/types';
  import { clock } from '$lib/clock.svelte';
  import { live } from '$lib/live.svelte';
  import { resource } from '$lib/resource.svelte';
  import { toasts } from '$lib/toasts.svelte';
  import Button from '$lib/ui/Button.svelte';
  import { glyphs } from '$lib/ui/glyphs';
  import Icon from '$lib/ui/Icon.svelte';
  import { scanText } from './scan';

  interface Props {
    /** Problems that the list of folders shows already. */
    known?: (string | undefined)[];
    /** The button that starts it. */
    action?: string;
    start?: () => Promise<unknown>;
  }

  let {
    known = [],
    action = 'Scan now',
    start = () => call(api.POST('/api/v1/library/scan')),
  }: Props = $props();

  const status = resource(() => call(api.GET('/api/v1/library/scan')));
  let busy = $state(false);
  const scan = $derived(status.data);

  $effect(() => live.on<ScanProgress>('library', (progress) => (status.data = progress)));

  async function toggle() {
    busy = true;
    try {
      await (scan?.running ? call(api.DELETE('/api/v1/library/scan')) : start());
      await status.load();
    } catch (error) {
      toasts.error(error);
    } finally {
      busy = false;
    }
  }
</script>

{#if scan}
  <div class="scan">
    <div class="text">
      <p>{scanText(scan, clock.now)}</p>
      {#if scan.running}
        <progress
          aria-label="Scan"
          max={scan.total || undefined}
          value={scan.total ? scan.checked : undefined}
        ></progress>
      {:else if scan.error && !known.includes(scan.error)}
        <p class="problem"><Icon d={glyphs.warning} size={18} />{scan.error}</p>
      {/if}
    </div>
    <Button {busy} onclick={toggle}>{scan.running ? 'Stop scan' : action}</Button>
  </div>
{/if}

<style>
  .scan {
    display: flex;
    align-items: center;
    gap: 16px;
  }

  .text {
    flex: 1;
    min-width: 0;
    overflow-wrap: anywhere;
    font-variant-numeric: tabular-nums;
  }

  .scan > :global(.button) {
    flex: none;
  }

  progress {
    display: block;
    width: 100%;
    height: 8px;
    margin-top: 8px;
    border: 0;
    border-radius: 4px;
    overflow: hidden;
    background: var(--raised);
    accent-color: var(--accent-text);
  }

  progress::-webkit-progress-bar {
    background: var(--raised);
  }

  progress::-webkit-progress-value {
    background: var(--accent-text);
  }

  progress::-moz-progress-bar {
    background: var(--accent-text);
  }

  .problem {
    display: flex;
    gap: 6px;
    margin-top: 4px;
    font-size: var(--size-s);
  }

  .problem :global(svg) {
    flex: none;
  }
</style>
