<script lang="ts">
  // Everything outside of an open dialog is out of reach, so sheets and the player show the
  // messages themselves. Only the list that opened last shows them.
  import { onMount } from 'svelte';
  import type { Toasts } from '$lib/toasts.svelte';
  import Toast from './Toast.svelte';

  let { toasts }: { toasts: Toasts } = $props();
  const me = {};
  const shown = $derived(toasts.places.at(-1) === me);

  onMount(() => toasts.place(me));
</script>

<!-- Always here, because screen readers only announce changes inside a region they know. -->
<div role="status">
  {#if shown}
    {#each toasts.items as toast (toast.id)}
      <Toast {toast} onclose={() => toasts.dismiss(toast.id)} />
    {/each}
  {/if}
</div>

<style>
  div {
    flex: none;
  }
</style>
