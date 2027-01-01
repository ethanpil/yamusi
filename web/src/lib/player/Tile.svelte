<script lang="ts">
  // Something that a receiver can play: an input or a preset.
  import { glyphs } from '$lib/ui/glyphs';
  import Icon from '$lib/ui/Icon.svelte';

  interface Props {
    icon: string;
    title: string;
    detail?: string;
    /** The selected zones play it. */
    on: boolean;
    onclick: () => void;
  }

  let { icon, title, detail, on, onclick }: Props = $props();
</script>

<button type="button" class={{ on }} aria-pressed={on} {onclick}>
  <Icon d={icon} size={24} />
  <span class="text">
    <span dir="auto">{title}</span>
    {#if detail}<span class="detail">{detail}</span>{/if}
  </span>
  {#if on}<Icon d={glyphs.check} size={20} stroke={2.4} />{/if}
</button>

<style>
  button {
    display: flex;
    align-items: center;
    gap: 8px;
    width: 100%;
    height: 100%;
    min-height: 56px;
    padding: 6px 12px;
    border: 0;
    border-radius: var(--radius);
    background: var(--card);
    font-weight: var(--bold);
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
    line-height: 1.25;
    overflow-wrap: anywhere;
  }

  .text span {
    display: block;
  }

  .detail {
    color: var(--muted);
    font-size: var(--size-s);
    font-weight: 400;
  }

  .on,
  .on:hover {
    background: var(--accent);
    color: var(--on-accent);
    box-shadow: var(--chosen);
  }

  .on .detail {
    color: inherit;
  }
</style>
