<script lang="ts">
  // Everything outside of an open dialog is out of reach, so sheets and the player show the
  // messages themselves. Only the list that opened last shows them.
  import { onMount } from 'svelte';
  import type { Toasts } from '$lib/toasts.svelte';
  import Toast from './Toast.svelte';

  interface Props {
    toasts: Toasts;
    /** Leaves out the messages up to this ID, where only news belong. */
    since?: number;
  }

  let { toasts, since = 0 }: Props = $props();
  const me = {};
  const shown = $derived(toasts.places.at(-1) === me ? toasts.items.filter((toast) => toast.id > since) : []);

  onMount(() => toasts.place(me));
</script>

<!-- Always here, because screen readers only announce changes inside a region they know. -->
<div role="status">
  {#each shown as toast (toast.id)}
    <Toast {toast} onclose={() => toasts.dismiss(toast.id)} />
  {/each}
</div>

<style>
  div {
    flex: none;
  }
</style>
