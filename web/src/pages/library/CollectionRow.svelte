<script lang="ts">
  // A row that leads to a folder or genre, with ways to play all of it.
  import Line from '$lib/ui/Line.svelte';
  import { isolated } from '$lib/bidi';
  import type { Playable } from '$lib/actions.svelte';
  import Cover from '$lib/ui/Cover.svelte';
  import { solids } from '$lib/ui/glyphs';
  import Icon from '$lib/ui/Icon.svelte';
  import IconButton from '$lib/ui/IconButton.svelte';
  import Menu from '$lib/ui/Menu.svelte';
  import { itemMenu, play, shuffle } from './collections';

  interface Props {
    item: Playable;
    href: string;
    detail: string;
    /** A line drawing instead of a colored shape. */
    icon?: string;
  }

  let { item, href, detail, icon }: Props = $props();

  /** Holds the item, because another one can get this row while the menu is open. */
  const menu = (item: Playable) => itemMenu(item, [{ label: 'Shuffle', run: () => shuffle(item) }]);
</script>

<!-- As high as a song, songHeight. -->
<div class="row">
  <a {href}>
    <span class="lead">
      {#if icon}<span class="icon"><Icon d={icon} size={24} /></span>{:else}<Cover name={item.title} />{/if}
    </span>
    <span class="text">
      <strong class="clip" dir="auto">{item.title}</strong>
      <span class="detail"><Line text={detail} /></span>
    </span>
  </a>
  <IconButton label={`Play ${isolated(item.title)}`} icon={solids.play} solid size={18} onclick={() => play(item)} />
  <Menu label={`More for ${isolated(item.title)}`} items={menu(item)} />
</div>

<style>
  .row {
    display: flex;
    align-items: center;
    height: 60px;
    margin: 0 -8px;
    border-radius: 12px;
  }

  @media (hover: hover) {
    .row:hover {
      background: var(--card);
    }
  }

  a {
    flex: 1;
    display: flex;
    align-items: center;
    gap: 12px;
    min-width: 0;
    height: 100%;
    padding: 0 8px;
    border-radius: 12px;
    color: inherit;
    text-decoration: none;
  }

  .lead {
    flex: none;
    width: 44px;
  }

  .icon {
    display: grid;
    place-items: center;
    height: 44px;
    border-radius: var(--radius-s);
    background: var(--raised);
  }

  .text {
    flex: 1;
    display: flex;
    flex-direction: column;
    min-width: 0;
    line-height: 1.3;
  }

  .detail {
    color: var(--muted);
    font-size: var(--size-s);
  }
</style>
