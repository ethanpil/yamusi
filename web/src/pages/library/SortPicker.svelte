<script lang="ts" generics="K extends SortKey">
  import Select from '$lib/ui/Select.svelte';
  import type { Sort, SortKey } from './sorts.svelte';

  let { sort }: { sort: Sort<K> } = $props();
</script>

<Select
  label="Sort by"
  value={sort.key}
  options={sort.options}
  onchange={(key) => (sort.key = key)}
/>
