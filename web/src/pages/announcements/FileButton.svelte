<script lang="ts">
  // Chooses an audio file and uploads it.
  import type { ComponentProps } from 'svelte';
  import { announcer } from '$lib/announce/announcer.svelte';
  import Button from '$lib/ui/Button.svelte';

  let { variant, text = 'Upload file' }: { variant?: ComponentProps<typeof Button>['variant']; text?: string } = $props();
  let input = $state<HTMLInputElement>();

  function choose(event: Event & { currentTarget: HTMLInputElement }) {
    const file = event.currentTarget.files?.[0];
    event.currentTarget.value = ''; // The same file can be chosen again.
    if (file) void announcer.upload(file);
  }
</script>

<Button {variant} onclick={() => input?.click()}>{text}</Button>
<!-- Some systems don't know that these are audio, such as WebM. -->
<input
  bind:this={input}
  type="file"
  accept="audio/*,.mp3,.m4a,.aac,.flac,.wav,.ogg,.oga,.opus,.webm,.aif,.aiff"
  aria-label="Audio file"
  hidden
  onchange={choose}
/>
