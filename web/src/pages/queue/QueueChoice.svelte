<script lang="ts">
  // A queue to choose from. Tapping it selects its zones.
  import { direction } from '$lib/bidi';
  import type { Stream } from '$lib/api/types';
  import { house, titleOf } from '$lib/house.svelte';
  import { selection } from '$lib/selection.svelte';
  import Cover from '$lib/ui/Cover.svelte';

  let { stream }: { stream: Stream } = $props();

  // If zones are selected, choosing between their queues must not add others.
  const zoneIds = $derived.by(() => {
    const selected = stream.zoneIds.filter((id) => selection.has(id));
    return selected.length ? selected : stream.zoneIds;
  });
</script>

<button type="button" onclick={() => selection.set(zoneIds)}>
  <Cover src={stream.now.artUrl} name={stream.now.album || stream.now.title || ''} pixels={52} />
  <span>
    <strong dir={direction(house.title(zoneIds))}>{house.title(zoneIds)}</strong>
    <span class="clip" dir="auto">{titleOf(stream.now)}</span>
  </span>
</button>

<style>
  button {
    display: grid;
    grid-template-columns: 52px minmax(0, 1fr);
    align-items: center;
    gap: 12px;
    width: 100%;
    padding: 8px 12px 8px 8px;
    border: 0;
    border-radius: var(--radius);
    background: var(--card);
    text-align: left;
  }

  @media (hover: hover) {
    button:hover {
      background: var(--raised);
    }
  }

  strong,
  span span {
    display: block;
  }

  strong {
    font-size: 17px;
    line-height: 1.2;
  }

  span span {
    color: var(--muted);
    font-size: var(--size-s);
  }
</style>
