<script lang="ts">
  import { isolated } from '$lib/bidi';
  import { api, call } from '$lib/api/client';
  import { automation } from '$lib/automation.svelte';
  import { facts } from '$lib/format';
  import { house } from '$lib/house.svelte';
  import { questions } from '$lib/questions.svelte';
  import { router, type Params } from '$lib/router.svelte';
  import { toasts } from '$lib/toasts.svelte';
  import Button from '$lib/ui/Button.svelte';
  import EmptyState from '$lib/ui/EmptyState.svelte';
  import { glyphs } from '$lib/ui/glyphs';
  import Icon from '$lib/ui/Icon.svelte';
  import PageHeader from '$lib/ui/PageHeader.svelte';
  import ZoneSettings from './ZoneSettings.svelte';

  let { params }: { params: Params } = $props();

  const back = { label: 'Receivers', href: '/settings/receivers' };
  const id = $derived(params.id ?? '');
  const receiver = $derived(house.receiver(id));
  const entry = $derived(house.receiverEntries.find((entry) => entry.id === id));
  let removing = $state(false);

  /** With the ID from before the question, because Back can show another receiver behind it. */
  async function remove(id: string, name: string) {
    const answer = await questions.ask({
      title: `Remove ${isolated(name)}?`,
      body: 'Its zones leave your groups. To bring it back, add it by address.',
      options: [{ id: 'remove', label: 'Remove receiver' }],
    });
    if (!answer) return;
    removing = true;
    try {
      await call(api.DELETE('/api/v1/receivers/{id}', { params: { path: { id } } }));
      toasts.show(`${isolated(name)} removed`);
      if (router.path.endsWith(`/${encodeURIComponent(id)}`)) router.go(back.href, { replace: true });
    } catch (error) {
      toasts.error(error);
    } finally {
      removing = false;
    }
  }
</script>

{#if receiver}
  <PageHeader
    title={receiver.name}
    detail={facts(
      receiver.online ? 'Online' : 'Offline',
      receiver.name !== receiver.model && receiver.model,
      receiver.host,
      receiver.firmware && `Firmware ${receiver.firmware}`,
    )}
    {back}
  >
    {#snippet actions()}
      <Button onclick={() => (automation.entry = { entry })}>Name and icon</Button>
      <Button variant="danger" busy={removing} onclick={() => remove(receiver.id, receiver.name)}>
        Remove receiver
      </Button>
    {/snippet}
  </PageHeader>
  {#if receiver.problem}
    <p><Icon d={glyphs.warning} size={20} />{receiver.problem}</p>
  {/if}
  <div class="zones">
    {#each receiver.zones as zone (zone.id)}<ZoneSettings {zone} />{/each}
  </div>
{:else if house.loaded}
  <PageHeader title="Receiver" {back} />
  <EmptyState text="This receiver is gone" />
{/if}

<style>
  p {
    display: flex;
    gap: 8px;
    margin-bottom: 18px;
  }

  p :global(svg) {
    flex: none;
  }

  .zones {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(min(100%, 320px), 1fr));
    align-items: start;
    gap: 12px;
  }
</style>
