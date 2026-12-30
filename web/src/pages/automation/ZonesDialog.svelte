<script lang="ts">
  // Chooses zones for a form. Nothing happens in them.
  import { untrack } from 'svelte';
  import { house } from '$lib/house.svelte';
  import { Selection } from '$lib/selection.svelte';
  import Button from '$lib/ui/Button.svelte';
  import Modal from '$lib/ui/Modal.svelte';
  import ZoneList from '$lib/zones/ZoneList.svelte';

  interface Props {
    zoneIds: string[];
    /** The only zones to offer, or null for all. */
    among?: string[] | null;
    onpick: (zoneIds: string[]) => void;
    onclose: () => void;
  }

  let { zoneIds, among = null, onpick, onclose }: Props = $props();

  const chosen = new Selection(house);
  // One that isn't offered would stay in without anybody seeing it.
  untrack(() => chosen.set(house.music(zoneIds).filter((id) => !among || among.includes(id))));
</script>

<Modal label="Choose zones" {onclose} class="chooser">
  <!-- svelte-ignore a11y_autofocus (a dialog must have the focus somewhere) -->
  <h2 tabindex="-1" autofocus>Choose zones</h2>
  <div class="zones"><ZoneList choosing={chosen} {among} /></div>
  <div class="actions">
    <Button variant="primary" disabled={!chosen.ids.length} onclick={() => onpick(chosen.ids)}>
      {chosen.ids.length ? 'Done' : 'Choose a zone'}
    </Button>
    <Button variant="plain" onclick={onclose}>Cancel</Button>
  </div>
</Modal>

<!-- The frame is that of ChooserDialog, which App always has. -->
<style>
  h2 {
    padding: 18px 18px 12px;
    font-size: 21px;
  }

  h2:focus {
    outline: none;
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
</style>
