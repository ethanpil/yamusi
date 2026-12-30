<script lang="ts">
  // Music that gave way to something else, such as the TV.
  import { isolated } from '$lib/bidi';
  import { actions } from '$lib/actions.svelte';
  import type { Resumable } from '$lib/api/types';
  import { titleOf } from '$lib/house.svelte';
  import Button from '$lib/ui/Button.svelte';
  import Cover from '$lib/ui/Cover.svelte';
  import { glyphs } from '$lib/ui/glyphs';
  import IconButton from '$lib/ui/IconButton.svelte';

  let { item }: { item: Resumable } = $props();

  const title = $derived(titleOf(item.now));
  let busy = $state(false);

  async function resume() {
    busy = true;
    await actions.resume(item);
    busy = false;
  }
</script>

<div class="offer">
  <span class="art"><Cover src={item.now.artUrl} name={item.now.album || title} pixels={44} /></span>
  <p>
    <strong class="clip" dir="auto">{title}</strong>
    <span>{item.reason}</span>
  </p>
  <Button variant="primary" {busy} aria-label={`Resume ${isolated(title)}`} onclick={resume}>Resume</Button>
  <IconButton
    label={`Dismiss ${isolated(title)}`}
    icon={glyphs.close}
    size={18}
    onclick={() => actions.dismissResumable(item.id)}
  />
</div>

<style>
  .offer {
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 8px 4px 8px 10px;
    border-radius: var(--radius);
    background: var(--card);
  }

  .art {
    flex: none;
    width: 44px;
  }

  p {
    flex: 1;
    min-width: 0;
    line-height: 1.3;
  }

  strong,
  p span {
    display: block;
  }

  p span {
    color: var(--muted);
    font-size: var(--size-s);
  }
</style>
