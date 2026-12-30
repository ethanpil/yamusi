<script lang="ts">
  import type { Folder } from '$lib/api/types';
  import { count } from '$lib/format';
  import CollectionRow from './CollectionRow.svelte';

  let { folder }: { folder: Folder } = $props();

  const icon = 'M3 7a2 2 0 0 1 2-2h4l2.500 3H19a2 2 0 0 1 2 2v7a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z';
</script>

<CollectionRow
  item={{ kind: 'folder', id: folder.id, title: folder.name }}
  href={`/folders/${folder.id}`}
  detail={count(folder.trackCount, 'song')}
  {icon}
/>
