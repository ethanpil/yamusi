<script lang="ts">
  // Asks where to play something, when no zone is selected, or where to move music.
  import { isolated } from '$lib/bidi';
  import type { Chooser } from '$lib/chooser.svelte';
  import { house } from '$lib/house.svelte';
  import { router } from '$lib/router.svelte';
  import { Selection } from '$lib/selection.svelte';
  import Button from '$lib/ui/Button.svelte';
  import Modal from '$lib/ui/Modal.svelte';
  import ZoneList from './ZoneList.svelte';

  let { chooser }: { chooser: Chooser } = $props();

  // Zones only count once the person decides, so that Cancel leaves everything as it was.
  const chosen = $derived(chooser.title === null ? null : new Selection(house));
  function addReceivers() {
    chooser.answer(null);
    router.go('/settings/receivers');
  }

  const moves = $derived(chooser.purpose === 'move');
  const title = $derived(
    moves
      ? `Move ${isolated(chooser.title ?? '')} to…`
      : `Where should ${isolated(chooser.title ?? '')} play?`,
  );
</script>

{#if chosen}
  <Modal label={title} onclose={() => chooser.answer(null)} class="chooser">
    <h2>{title}</h2>
    <!-- "Play to every zone?" was the last question, so nobody has to tap Play after "Yes". -->
    <div class="zones">
      <ZoneList choosing={chosen} among={chooser.among} onall={() => chooser.answer(chosen.musicIds)} />
    </div>
    <div class="actions">
      {#if house.loaded && !house.receivers.length}
        <Button variant="primary" onclick={addReceivers}>Add receivers</Button>
      {:else}
        <Button
          variant="primary"
          disabled={!chosen.musicIds.length}
          onclick={() => chooser.answer(chosen.musicIds)}
        >
          {chosen.musicIds.length ? `${moves ? 'Move to' : 'Play in'} ${isolated(chosen.title)}` : 'Choose a zone'}
        </Button>
      {/if}
      <Button variant="plain" onclick={() => chooser.answer(null)}>Cancel</Button>
    </div>
  </Modal>
{/if}

<style>
  :global(dialog.chooser) {
    width: calc(100% - 32px);
    max-width: 400px;
    max-height: calc(100dvh - 32px);
    border: 1px solid var(--line);
    border-radius: var(--radius-l);
    --primary: var(--accent);
    --on-primary: var(--on-accent);
  }

  h2 {
    padding: 18px 18px 12px;
    font-size: 21px;
    overflow-wrap: anywhere;
  }

  .zones {
    min-height: 0;
    padding: 0 18px;
    overflow-y: auto;
  }

  .actions {
    display: flex;
    flex-direction: column;
    gap: 4px;
    padding: 12px 18px 14px;
  }

  .actions :global(.primary) {
    min-height: 50px;
    border-radius: 25px;
  }
</style>
