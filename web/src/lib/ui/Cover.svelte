<script lang="ts">
  // A picture, up to four beside each other, or a colored shape if there is none. It fills the width of its box, and its text is
  // always next to it, so screen readers skip it.
  import { artAt, hash, hasArt, noArt } from '$lib/art';

  interface Props {
    /** The artUrl from the server, or the artUrls of a playlist. */
    src?: string | string[];
    /** The title. It picks the shape and colors, so they stay the same. */
    name: string;
    /** The widest it gets, in CSS pixels. Picks the size to load. */
    pixels?: number;
    /** For people. */
    round?: boolean;
    /** Load it right away, not when it scrolls into view. */
    eager?: boolean;
  }

  let { src, name, pixels = 200, round = false, eager = false }: Props = $props();

  const looks = 6;
  const shapes = 5;
  const id = $derived(hash(name));
  const pictures = $derived((typeof src === 'string' ? [src] : (src ?? [])).filter(hasArt).slice(0, 4));
  const width = $derived(pictures.length > 1 ? pixels / 2 : pixels);
</script>

<div class={['cover', `look${id % looks}`, { round }]} aria-hidden="true">
  {#if pictures.length}
    <div class={['pictures', `of${pictures.length}`]}>
      {#each pictures as picture (picture)}
        <img
          src={artAt(picture, width)}
          alt=""
          loading={eager ? 'eager' : 'lazy'}
          decoding="async"
          draggable="false"
          onerror={() => noArt(picture)}
        />
      {/each}
    </div>
  {:else}
    <div class={['shape', `shape${id % shapes}`]}></div>
  {/if}
</div>

<style>
  .cover {
    display: grid;
    place-items: center;
    width: 100%;
    aspect-ratio: 1;
    overflow: hidden;
    border-radius: var(--radius-s);
    background: var(--c1);
  }

  .round {
    border-radius: 50%;
  }

  .pictures {
    display: grid;
    grid-template: 100% / 100%;
    width: 100%;
    height: 100%;
  }

  .of2 {
    grid-template: 100% / 50% 50%;
  }

  .of3,
  .of4 {
    grid-template: 50% 50% / 50% 50%;
  }

  .of3 :first-child {
    grid-row: span 2;
  }

  img {
    width: 100%;
    height: 100%;
    object-fit: cover;
    background: var(--raised);
  }

  .shape {
    width: 58%;
    height: 58%;
    background: var(--c2);
  }

  .look0 {
    --c1: #e4572e;
    --c2: #ffd9c7;
  }

  .look1 {
    --c1: #3f6c8f;
    --c2: #f3e9d2;
  }

  .look2 {
    --c1: #d9a441;
    --c2: #5b2333;
  }

  .look3 {
    --c1: #6b4e9b;
    --c2: #f6b8c8;
  }

  .look4 {
    --c1: #2d8a80;
    --c2: #f7e6a6;
  }

  .look5 {
    --c1: #f1e3d6;
    --c2: #c23b4e;
  }

  .shape0 {
    border-radius: 50%;
  }

  .shape1 {
    border-radius: 50% 0 50% 50%;
  }

  .shape2 {
    border-radius: 0 100% 0 0;
  }

  .shape3 {
    border-radius: 12px;
  }

  .shape4 {
    border-radius: 100% 0 0 0;
  }
</style>
