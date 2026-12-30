<script lang="ts">
  // Opens the queue. While it is open, the button goes back to the page before.
  import { house } from '$lib/house.svelte';
  import { router } from '$lib/router.svelte';
  import { glyphs } from '$lib/ui/glyphs';
  import IconButton from '$lib/ui/IconButton.svelte';

  const open = $derived(router.path === '/queue');
  // Any queue counts, because the page lets people choose one. An open page keeps the button that closes it.
  const useful = $derived(open || house.streams.some((stream) => stream.queue));

  function toggle(event: MouseEvent) {
    if (event.detail > 1) return; // A double click would undo itself.
    if (open) router.back();
    else router.go('/queue');
  }
</script>

{#if useful}
  <span class={{ open }}>
    <IconButton
      label="Queue"
      aria-pressed={open}
      icon={glyphs.queue}
      size={24}
      onclick={toggle}
    />
  </span>
{/if}

<style>
  span {
    flex: none;
    display: flex;
    border-radius: 50%;
  }

  /* The colors of the bar, the other way around. */
  .open {
    background: var(--pressed, var(--text));
    color: var(--on-pressed, var(--bg));
  }
</style>
