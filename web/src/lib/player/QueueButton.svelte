<script lang="ts">
  // Opens the queue. While it is open, the button goes back to the page before.
  import { house } from '$lib/house.svelte';
  import { router } from '$lib/router.svelte';
  import { glyphs } from '$lib/ui/glyphs';
  import Icon from '$lib/ui/Icon.svelte';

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
  <button type="button" class={{ open }} aria-label="Queue" title="Queue" aria-pressed={open} onclick={toggle}>
    <Icon d={glyphs.queue} size={26} stroke={2.4} /><span>Queue</span>
  </button>
{/if}

<style>
  /* Looks like the Announce button, so that it stands out from the buttons for the song. */
  button {
    flex: none;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    gap: 6px;
    min-height: 48px;
    margin-left: 6px;
    padding: 6px 16px 6px 12px;
    border: 2px solid currentColor;
    border-radius: 24px;
    background: none;
    font-weight: var(--bold);
  }

  @media (hover: hover) {
    button:hover {
      background: color-mix(in srgb, currentColor 14%, transparent);
    }
  }

  /* The colors of the bar, the other way around. */
  .open,
  .open:hover {
    border-color: transparent;
    background: var(--pressed, var(--text));
    color: var(--on-pressed, var(--bg));
  }

  /* Without much room, the song needs it more than the word does. */
  @media (max-width: 1439px) {
    span {
      display: none;
    }

    button {
      width: 48px;
      height: 48px;
      margin-left: 0;
      padding: 0;
    }
  }
</style>
