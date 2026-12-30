<script lang="ts">
  // A volume to save. Nothing changes in the zones.
  import { glyphs } from '$lib/ui/glyphs';
  import Icon from '$lib/ui/Icon.svelte';
  import Slider from '$lib/ui/Slider.svelte';

  interface Props {
    label: string;
    value: number;
    onchange: (value: number) => void;
  }

  let { label, value, onchange }: Props = $props();
</script>

<div>
  <Icon d={glyphs.volume} size={20} />
  <Slider {label} {value} oninput={onchange} {onchange} />
  <output>{value}</output>
</div>

<style>
  div {
    display: flex;
    align-items: center;
    gap: 10px;
  }

  div > :global(svg) {
    flex: none;
  }

  output {
    width: 28px;
    text-align: right;
    font-size: var(--size-s);
    font-variant-numeric: tabular-nums;
  }
</style>
