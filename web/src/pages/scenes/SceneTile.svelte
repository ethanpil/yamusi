<script lang="ts">
  // One tap does what the scene says.
  import { actions } from '$lib/actions.svelte';
  import type { Scene } from '$lib/api/types';
  import { iconPath } from '$lib/icons';
  import Icon from '$lib/ui/Icon.svelte';

  let { scene }: { scene: Scene } = $props();
  /** Waking and linking receivers can take seconds, and a second tap would start it again. */
  let busy = $state(false);

  async function run() {
    if (busy) return;
    busy = true;
    await actions.runScene(scene);
    busy = false;
  }
</script>

<button type="button" aria-busy={busy || undefined} onclick={run}>
  <Icon d={iconPath(scene.icon)} size={30} />
  <strong dir="auto">{scene.name}</strong>
</button>

<style>
  button {
    display: flex;
    align-items: center;
    gap: 12px;
    width: 100%;
    height: 100%;
    min-height: 76px;
    padding: 10px 16px;
    border: 0;
    border-radius: var(--radius-l);
    background: var(--card);
    text-align: left;
  }

  @media (hover: hover) {
    button:hover {
      background: var(--raised);
    }
  }

  button :global(svg) {
    flex: none;
    color: var(--accent-text);
  }

  strong {
    display: -webkit-box;
    -webkit-box-orient: vertical;
    -webkit-line-clamp: 3;
    line-clamp: 3;
    overflow: hidden;
    min-width: 0;
    font-size: 17px;
    line-height: 1.2;
    overflow-wrap: anywhere;
  }

  [aria-busy] {
    animation: wait 0.7s ease-in-out infinite alternate;
  }

  @keyframes wait {
    to {
      opacity: 0.55;
    }
  }
</style>
