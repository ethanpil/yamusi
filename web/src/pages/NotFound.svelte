<script lang="ts">
  import { router } from '$lib/router.svelte';
  import Button from '$lib/ui/Button.svelte';
  import PageHeader from '$lib/ui/PageHeader.svelte';
</script>

<PageHeader title="Page not found">
  {#snippet actions()}<Button onclick={() => router.go('/')}>Go home</Button>{/snippet}
</PageHeader>
