<script lang="ts">
  import type { HTMLButtonAttributes } from 'svelte/elements';
  import Icon from './Icon.svelte';

  interface Props extends Omit<HTMLButtonAttributes, 'aria-label' | 'children'> {
    /** What the button does. Read aloud, and shown on hover. */
    label: string;
    /** An SVG path in a 24 by 24 box. */
    icon: string;
    size?: number;
    element?: HTMLButtonElement;
  }

  let {
    label,
    icon,
    size = 22,
    type = 'button',
    class: extra,
    element = $bindable(),
    ...rest
  }: Props = $props();
</script>

<button
  {...rest}
  {type}
  class={['icon-button', extra]}
  aria-label={label}
  title={label}
  bind:this={element}
>
  <Icon d={icon} {size} stroke={2.2} />
</button>

<style>
  .icon-button {
    flex: none;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    width: var(--tap);
    height: var(--tap);
    padding: 0;
    border: 0;
    border-radius: 50%;
    background: none;
  }

  .icon-button:hover:enabled {
    background: color-mix(in srgb, currentColor 14%, transparent);
  }

  .icon-button:disabled {
    opacity: 0.45;
  }
</style>
