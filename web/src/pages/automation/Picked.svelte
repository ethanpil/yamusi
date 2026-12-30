<script lang="ts">
  // What was picked, as a row that opens the picker again.
  import { hasIsolated } from '$lib/bidi';
  import { glyphs } from '$lib/ui/glyphs';
  import Icon from '$lib/ui/Icon.svelte';
  import IconButton from '$lib/ui/IconButton.svelte';

  interface Props {
    icon?: string;
    /** What to do if nothing was picked, such as "Choose zones". */
    action: string;
    title?: string;
    detail?: string;
    /** Takes it off again. */
    onremove?: () => void;
    onclick: () => void;
  }

  let { icon, action, title, detail, onremove, onclick }: Props = $props();
  const joined = $derived(!!title && hasIsolated(title));
</script>

<div class="picked">
  <button type="button" {onclick}>
    {#if title}
      {#if icon}<Icon d={icon} size={24} />{/if}
      <span class="text">
        <!-- Several zones aren't one name. A Hebrew one among them must not turn the others around. -->
        <strong dir={joined ? undefined : 'auto'}>{title}</strong>
        {#if detail}<span class="muted">{detail}</span>{/if}
      </span>
    {:else}
      <span class="text">{action}</span>
    {/if}
    {#if !onremove}<Icon d={glyphs.forward} size={20} />{/if}
  </button>
  {#if onremove}<IconButton label="Remove" icon={glyphs.close} size={18} onclick={onremove} />{/if}
</div>

<style>
  .picked {
    display: flex;
    align-items: center;
    border-radius: 12px;
    background: var(--card);
  }

  button {
    flex: 1;
    display: flex;
    align-items: center;
    gap: 12px;
    min-width: 0;
    min-height: 56px;
    padding: 6px 14px;
    border: 0;
    border-radius: 12px;
    background: none;
    text-align: left;
  }

  @media (hover: hover) {
    button:hover {
      background: var(--raised);
    }
  }

  button :global(svg) {
    flex: none;
  }

  .text {
    flex: 1;
    min-width: 0;
    line-height: 1.3;
    overflow-wrap: anywhere;
  }

  strong,
  .muted {
    display: block;
  }

  .muted {
    font-size: var(--size-s);
  }
</style>
