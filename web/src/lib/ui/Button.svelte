<script lang="ts">
  import type { Snippet } from 'svelte';
  import type { HTMLButtonAttributes } from 'svelte/elements';

  interface Props extends HTMLButtonAttributes {
    /** primary: the main action. quiet: other actions. outline: on a colored bar. plain: without a
     * shape, such as Cancel. danger: deletes. */
    variant?: 'primary' | 'quiet' | 'outline' | 'plain' | 'danger';
    /** Shows that work is going on, and ignores clicks. */
    busy?: boolean;
    children: Snippet;
  }

  let {
    variant = 'quiet',
    busy = false,
    type = 'button',
    class: extra,
    onclick,
    children,
    ...rest
  }: Props = $props();
</script>

<!-- aria-disabled instead of disabled while busy, so the button keeps the focus. -->
<button
  {...rest}
  {type}
  class={['button', variant, extra]}
  aria-busy={busy || undefined}
  aria-disabled={busy || undefined}
  onclick={(event) => (busy ? event.preventDefault() : onclick?.(event))}
>
  {@render children()}
</button>

<style>
  .button {
    min-height: var(--tap);
    padding: 6px 18px;
    border: 2px solid transparent;
    border-radius: 22px;
    font-weight: var(--bold);
    overflow-wrap: break-word; /* Not "anywhere", which lets a narrow row break short words, too. */
  }

  .primary {
    background: var(--primary);
    color: var(--on-primary);
  }

  .quiet {
    background: var(--raised);
  }

  .outline {
    background: none;
    border-color: currentColor;
  }

  .plain {
    background: none;
  }

  .danger {
    background: none;
    border-color: currentColor;
    color: var(--danger);
  }

  .button:disabled,
  .button[aria-disabled='true'] {
    opacity: 0.55;
  }
</style>
