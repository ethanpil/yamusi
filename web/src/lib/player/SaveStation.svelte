<script lang="ts">
  // Saves a station that a search found, or deletes the saved one.
  import { isolated } from '$lib/bidi';
  import { deleteStation, saveStation } from '$lib/stations';
  import { glyphs } from '$lib/ui/glyphs';
  import IconButton from '$lib/ui/IconButton.svelte';

  interface Props {
    name: string;
    /** What the search calls it. */
    foundId: string;
    /** What it is saved as, if it is. */
    savedId?: string;
  }

  let { name, foundId, savedId }: Props = $props();
  let busy = $state(false);

  /** The second tap of a double tap must not take the change back. */
  const settleMs = 400;
  let changedAt = -settleMs;

  async function flip() {
    if (busy || performance.now() - changedAt < settleMs) return;
    busy = true;
    await (savedId ? deleteStation({ id: savedId, name }) : saveStation(foundId));
    changedAt = performance.now();
    busy = false;
  }
</script>

<IconButton
  label={`${savedId ? 'Delete' : 'Save'} ${isolated(name)}`}
  icon={savedId ? glyphs.check : glyphs.plus}
  aria-busy={busy || undefined}
  onclick={flip}
/>
