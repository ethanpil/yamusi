<script lang="ts">
  // The scenes on the start page.
  import { api, call } from '$lib/api/client';
  import { resource } from '$lib/resource.svelte';
  import SceneTile from './SceneTile.svelte';

  const scenes = resource(() => call(api.GET('/api/v1/scenes')), ['scenes']);
</script>

{#if scenes.data?.items.length}
  <section>
    <h2><a href="/scenes">Scenes</a></h2>
    <ul aria-label="Scenes">
      {#each scenes.data.items as scene (scene.id)}<li><SceneTile {scene} /></li>{/each}
    </ul>
  </section>
{/if}

<style>
  section {
    margin-bottom: 24px;
  }

  a {
    display: inline-flex;
    align-items: center;
    min-height: var(--tap);
    color: inherit;
    text-decoration: none;
  }

  @media (hover: hover) {
    a:hover {
      text-decoration: underline;
    }
  }

  ul {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(156px, 1fr));
    gap: 10px;
    margin: 4px 0 0;
    padding: 0;
    list-style: none;
  }
</style>
