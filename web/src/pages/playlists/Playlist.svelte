<script lang="ts">
  import type { Params } from '$lib/router.svelte';
  import PlaylistView from './PlaylistView.svelte';

  let { params }: { params: Params } = $props();
</script>

<!-- Keyed, so that nothing of one playlist, such as an open dialog, stays for the next one. -->
{#key params.id}<PlaylistView id={params.id ?? ''} />{/key}
