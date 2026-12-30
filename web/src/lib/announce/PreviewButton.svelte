<script lang="ts">
  // Plays an announcement on this device only.
  import type { Announcement } from '../api/types';
  import { isolated } from '../bidi';
  import { glyphs, solids } from '../ui/glyphs';
  import IconButton from '../ui/IconButton.svelte';
  import { preview } from './preview.svelte';

  let { announcement }: { announcement: Announcement } = $props();
  const on = $derived(preview.id === announcement.id);
  const name = $derived(isolated(announcement.name || 'announcement'));
</script>

<IconButton
  label={on ? `Stop ${name} here` : `Listen to ${name} here`}
  icon={on ? solids.stop : glyphs.listen}
  solid={on}
  onclick={() => preview.toggle(announcement)}
/>
