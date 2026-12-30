<script lang="ts">
  // Why there is no music, and what to do about it.
  import { api, call } from '$lib/api/client';
  import { count } from '$lib/format';
  import { resource } from '$lib/resource.svelte';
  import { router } from '$lib/router.svelte';
  import Button from '$lib/ui/Button.svelte';
  import EmptyState from '$lib/ui/EmptyState.svelte';
  import Loaded from '$lib/ui/Loaded.svelte';
  import { scan } from './scan.svelte';

  const sources = resource(async () => (await call(api.GET('/api/v1/library/sources'))).items);
  void scan.load();

  const settings = () => router.go('/settings/folders');
</script>

<Loaded resource={sources}>
  {#snippet children(folders)}
    {#if !folders.length}
      <EmptyState text="No music yet">
        <Button variant="primary" onclick={settings}>Add music folder</Button>
      </EmptyState>
    {:else if scan.progress?.running}
      <div role="status">
        <EmptyState text="Scanning library…">
          {#if scan.progress.total}
            <progress
              aria-label="Scan"
              max={scan.progress.total}
              value={scan.progress.checked}
              title={count(scan.progress.checked, 'file')}
            ></progress>
          {/if}
        </EmptyState>
      </div>
    {:else}
      <EmptyState text={folders.find((folder) => folder.problem)?.problem ?? 'No songs found'}>
        <Button onclick={settings}>Music folders</Button>
      </EmptyState>
    {/if}
  {/snippet}
</Loaded>

<style>
  progress {
    width: min(100%, 280px);
  }
</style>
