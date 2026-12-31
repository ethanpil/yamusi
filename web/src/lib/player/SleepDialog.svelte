<script lang="ts">
  import { actions as run } from '$lib/actions.svelte';
  import { length } from '$lib/format';
  import { isPlaying } from '$lib/house.svelte';
  import { player } from '$lib/player.svelte';
  import Button from '$lib/ui/Button.svelte';
  import Dialog from '$lib/ui/Dialog.svelte';
  import Switch from '$lib/ui/Switch.svelte';
  import { finishSong } from './finishSong.svelte';

  let { onclose }: { onclose: () => void } = $props();

  const choices = [15, 30, 45, 60, 90, 120, 180, 360, 720];
  /** Only a song ends. With anything else, the zones would go off at once. */
  const song = $derived(!!player.stream?.queue && isPlaying(player.stream));

  function set(minutes: number, afterSong = false) {
    onclose();
    void run.sleep(minutes, afterSong);
  }
</script>

<Dialog open title="Sleep timer" {onclose}>
  <Switch label="Finish the song" on={finishSong.on} onchange={async (on) => finishSong.set(on)} />
  <div>
    {#each choices as minutes (minutes)}
      <Button onclick={() => set(minutes, finishSong.on)}>{length(minutes * 60)}</Button>
    {/each}
    {#if song}<Button onclick={() => set(0, true)}>End of song</Button>{/if}
  </div>
  {#snippet actions()}
    {#if player.sleepAt}
      <Button variant="primary" onclick={() => set(0)}>Turn off timer</Button>
    {/if}
    <Button variant="plain" onclick={onclose}>Cancel</Button>
  {/snippet}
</Dialog>

<style>
  div {
    display: grid;
    grid-template-columns: repeat(3, 1fr);
    gap: 8px;
    margin-top: 6px;
  }

  div :global(.button) {
    padding: 6px 4px;
  }

  div :global(.button:nth-child(10)) {
    grid-column: 1 / -1;
  }
</style>
