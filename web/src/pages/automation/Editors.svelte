<script lang="ts">
  import { automation } from '$lib/automation.svelte';
  import SceneEditor from './SceneEditor.svelte';
  import ScheduleEditor from './ScheduleEditor.svelte';
</script>

{#if automation.scene}
  <SceneEditor form={automation.scene} onclose={() => (automation.scene = null)} />
{/if}
{#if automation.schedule}
  <ScheduleEditor form={automation.schedule} onclose={() => (automation.schedule = null)} />
{/if}
