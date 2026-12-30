<script lang="ts">
  // For the button that opens the zones on phones, such as "Zones: Cooking" or "3 zones: Den + …". The names are apart, so
  // that one in Hebrew loses its end and not its start if there is no room.
  import type { Selection } from '$lib/selection.svelte';

  let { selection }: { selection: Selection } = $props();
</script>

<span class="label">
  <span class="before">{selection.listed ? `${selection.listed} zones` : 'Zones'}{': '}</span><span class="clip" dir="auto"
    >{selection.title}</span
  >
</span>

<style>
  .label {
    display: flex;
    justify-content: center;
  }

  .before {
    flex: none;
    white-space: pre;
  }
</style>
