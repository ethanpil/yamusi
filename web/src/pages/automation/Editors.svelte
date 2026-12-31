<script lang="ts">
  import { automation } from '$lib/automation.svelte';
  import EntryDialog from '$lib/zones/EntryDialog.svelte';
  import SceneEditor from './SceneEditor.svelte';
  import ScheduleEditor from './ScheduleEditor.svelte';
</script>

{#if automation.scene}
  <SceneEditor form={automation.scene} onclose={() => (automation.scene = null)} />
{/if}
{#if automation.entry}
  <EntryDialog {...automation.entry} onclose={() => (automation.entry = null)} />
{/if}
{#if automation.schedule}
  <ScheduleEditor form={automation.schedule} onclose={() => (automation.schedule = null)} />
{/if}
