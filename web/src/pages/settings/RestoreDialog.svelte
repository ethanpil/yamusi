<script lang="ts">
  // How far a restore is, and what it left out. App shows it, because people can leave the page meanwhile.
  import Button from '$lib/ui/Button.svelte';
  import Dialog from '$lib/ui/Dialog.svelte';
  import { restore } from './restore.svelte';

  const close = () => (restore.warnings = []);
</script>

{#if restore.sent !== null}
  {const percent = $derived(Math.floor(restore.sent * 100))}
  <Dialog open title="Restore backup" onclose={() => restore.cancel()}>
    <p role="status">{percent < 100 ? 'Uploading…' : 'Restoring…'}</p>
    <progress max="100" value={percent < 100 ? percent : undefined} aria-label="Progress"></progress>
    {#snippet actions()}
      {#if percent < 100}<Button variant="plain" onclick={() => restore.cancel()}>Cancel</Button>{/if}
    {/snippet}
  </Dialog>
{:else if restore.warnings.length}
  <Dialog open title="Restored with problems" onclose={close}>
    <ul>
      {#each restore.warnings as warning, i (i)}<li>{warning}</li>{/each}
    </ul>
    {#snippet actions()}
      <Button variant="primary" onclick={close}>Close</Button>
    {/snippet}
  </Dialog>
{/if}

<style>
  progress {
    width: 100%;
    margin: 10px 0 12px;
    accent-color: var(--accent-text);
  }

  ul {
    display: flex;
    flex-direction: column;
    gap: 10px;
    margin: 0;
    padding: 0;
    list-style: none;
    overflow-wrap: anywhere;
    line-height: 1.35;
  }
</style>
