<script lang="ts">
  // Makes a playlist from an M3U file, and tells what it couldn't find.
  import { api, call } from '$lib/api/client';
  import type { PlaylistImport } from '$lib/api/types';
  import { router } from '$lib/router.svelte';
  import { toasts } from '$lib/toasts.svelte';
  import Button from '$lib/ui/Button.svelte';
  import ImportReport from './ImportReport.svelte';

  /** As much as the server takes. */
  const maxBytes = 16 * 1024 * 1024;

  let input = $state<HTMLInputElement>();
  let busy = $state(false);
  let report = $state.raw<PlaylistImport | null>(null);

  async function load(file: File) {
    if (file.size > maxBytes) {
      toasts.show('This file is too large. Choose an M3U file.', { tone: 'error' });
      return;
    }
    busy = true;
    try {
      const found = await call(
        api.POST('/api/v1/playlists/import', {
          params: { query: { fileName: file.name } },
          body: '', // The type of the document. The serializer sends the file as it is.
          bodySerializer: () => file,
          headers: { 'Content-Type': 'application/octet-stream' },
        }),
      );
      if (!found.playlist || found.notFoundTotal || found.stationsTotal) report = found;
      else open(found);
    } catch (error) {
      toasts.error(error);
    } finally {
      busy = false;
    }
  }

  function open({ playlist }: PlaylistImport) {
    report = null;
    if (playlist) router.go(`/playlists/${playlist.id}`);
  }

  function choose(event: Event & { currentTarget: HTMLInputElement }) {
    const file = event.currentTarget.files?.[0];
    event.currentTarget.value = ''; // The same file can be chosen again.
    if (file) void load(file);
  }
</script>

<Button {busy} onclick={() => input?.click()}>{busy ? 'Importing…' : 'Import'}</Button>
<input
  bind:this={input}
  type="file"
  accept=".m3u,.m3u8,audio/x-mpegurl,audio/mpegurl,application/vnd.apple.mpegurl"
  aria-label="M3U file"
  hidden
  onchange={choose}
/>
{#if report}
  {const found = $derived(report)}
  <ImportReport {found} onopen={() => open(found)} onclose={() => (report = null)} />
{/if}
