<script lang="ts">
  // The color schemes, each with a sample of its colors in the current theme.
  import { schemes, theme } from '$lib/theme.svelte';
  import { glyphs } from '$lib/ui/glyphs';
  import Icon from '$lib/ui/Icon.svelte';

  const id = $props.id();
</script>

<div role="radiogroup" aria-label="Color scheme">
  {#each schemes as { value, label } (value)}
    <label class={{ on: theme.scheme === value }}>
      <input type="radio" name={id} checked={theme.scheme === value} onchange={() => theme.setScheme(value)} />
      <span class="sample" data-scheme={value}>
        {#if theme.scheme === value}<Icon d={glyphs.check} size={20} stroke={3} />{/if}
      </span>
      {label}
    </label>
  {/each}
</div>

<style>
  div {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(140px, 1fr));
    gap: 8px;
  }

  label {
    position: relative;
    display: flex;
    align-items: center;
    gap: 12px;
    min-height: 60px;
    padding: 8px 12px;
    border: 2px solid transparent;
    border-radius: var(--radius);
    background: var(--card);
    font-weight: var(--bold);
    cursor: pointer;
  }

  .on {
    border-color: var(--accent-text);
  }

  .sample {
    flex: none;
    display: grid;
    place-items: center;
    width: 40px;
    height: 40px;
    border: 6px solid var(--raised);
    border-radius: 50%;
    background: var(--accent);
    color: var(--on-accent);
  }

  input {
    position: absolute;
    inset: 0;
    margin: 0;
    opacity: 0;
    cursor: pointer;
  }

  label:has(:focus-visible) {
    outline: 3px solid var(--focus);
    outline-offset: 2px;
  }

  @media (hover: hover) {
    label:hover {
      background: var(--raised);
    }
  }
</style>
