<script lang="ts">
  import { isolated } from '$lib/bidi';
  import { api, call } from '$lib/api/client';
  import { count, facts } from '$lib/format';
  import { house } from '$lib/house.svelte';
  import { iconPath } from '$lib/icons';
  import { testPage } from '$lib/receiverTest';
  import { router } from '$lib/router.svelte';
  import { toasts } from '$lib/toasts.svelte';
  import Button from '$lib/ui/Button.svelte';
  import EmptyState from '$lib/ui/EmptyState.svelte';
  import PageHeader from '$lib/ui/PageHeader.svelte';
  import FieldDialog from './FieldDialog.svelte';
  import Row from './Row.svelte';
  import Section from './Section.svelte';

  let searching = $state(false);
  let adding = $state(false);

  async function search() {
    searching = true;
    try {
      const { items, added } = await call(api.POST('/api/v1/receivers/search'));
      const names = items.filter(({ id }) => added.includes(id)).map(({ name }) => name);
      toasts.show(names.length ? `Found ${names.map(isolated).join(', ')}` : 'No new receivers found');
    } catch (error) {
      toasts.error(error);
    } finally {
      searching = false;
    }
  }

  async function add(host: string) {
    const { name } = await call(api.POST('/api/v1/receivers', { body: { host } }));
    toasts.show(`${isolated(name)} added`);
  }
</script>

<PageHeader title="Receivers" back={{ label: 'Settings', href: '/settings' }}>
  {#snippet actions()}
    <Button variant="primary" busy={searching} onclick={search}>
      {searching ? 'Searching…' : 'Find receivers'}
    </Button>
    <Button onclick={() => (adding = true)}>Add by address</Button>
    {#if house.receivers.length}
      <Button onclick={() => router.go(testPage)}>Test receivers</Button>
    {/if}
  {/snippet}
</PageHeader>

<Section>
  {#each house.receivers as receiver (receiver.id)}
    <Row
      href={`/settings/receivers/${encodeURIComponent(receiver.id)}`}
      icon={iconPath(receiver.icon)}
      title={receiver.name}
      detail={facts(
        receiver.online ? 'Online' : 'Offline',
        receiver.name !== receiver.model && receiver.model,
        receiver.host,
        count(receiver.zones.length, 'zone'),
      )}
      problem={receiver.problem}
    />
  {:else}
    {#if house.loaded}<EmptyState text="No receivers yet" />{/if}
  {/each}
</Section>

{#if adding}
  <FieldDialog
    title="Add receiver"
    label="IP address"
    action="Add receiver"
    required="Enter an address, such as 192.168.1.20"
    input={{ maxlength: 260, autocapitalize: 'none', spellcheck: false, inputmode: 'url' }}
    onsave={add}
    onclose={() => (adding = false)}
  />
{/if}
