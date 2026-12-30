<script lang="ts">
  // Shows a new API token, once.
  import { copyFrom } from '$lib/copy';
  import Button from '$lib/ui/Button.svelte';
  import Dialog from '$lib/ui/Dialog.svelte';
  import Field from './Field.svelte';

  let { secret, onclose }: { secret: string; onclose: () => void } = $props();
  let copied = $state(false);
  let field = $state<HTMLInputElement>();

  async function copy() {
    copied = !!field && (await copyFrom(field));
  }
</script>

<Dialog open title="Copy your token now" {onclose}>
  <Field
    label="Token"
    readonly
    value={secret}
    bind:element={field}
    onfocus={() => field?.select()}
  />
  <p>You won't see it again.</p>
  {#snippet actions()}
    <Button variant="primary" onclick={copy}>
      <span role="status">{copied ? 'Token copied' : 'Copy token'}</span>
    </Button>
    <Button variant="plain" onclick={onclose}>Done</Button>
  {/snippet}
</Dialog>

<style>
  p {
    margin-top: 8px;
  }
</style>
