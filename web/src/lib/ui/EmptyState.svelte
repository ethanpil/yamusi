<script lang="ts">
  import type { Snippet } from 'svelte';

  interface Props {
    /** One short line, such as "No playlists yet". */
    text: string;
    /** A button, if there is something to do. */
    children?: Snippet;
  }

  let { text, children }: Props = $props();
</script>

<div>
  <p>{text}</p>
  {@render children?.()}
</div>

<style>
  div {
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 14px;
    padding: 48px 16px;
    text-align: center;
  }

  p {
    color: var(--muted);
    font-size: var(--size-l);
  }
</style>
