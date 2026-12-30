<script lang="ts">
  // What a schedule or a scene starts.
  import type { Content } from '$lib/automation.svelte';
  import ContentPicker from './ContentPicker.svelte';
  import { iconOf, labelOf } from './kinds';
  import Part from './Part.svelte';
  import Picked from './Picked.svelte';

  interface Props {
    content: Content | null;
    /** Offers scenes and announcements, too. */
    all?: boolean;
    /** It can go without. */
    optional?: boolean;
    problem?: string;
    onpick: (content: Content | null) => void;
  }

  let { content, all, optional, problem, onpick }: Props = $props();
  let open = $state(false);
</script>

<Part label="Play" {problem}>
  <Picked
    action={optional ? 'Nothing' : 'Choose what to play'}
    icon={content ? iconOf(content) : undefined}
    title={content?.title}
    detail={content ? labelOf(content) : undefined}
    onremove={optional && content ? () => onpick(null) : undefined}
    onclick={() => (open = true)}
  />
</Part>

{#if open}
  <ContentPicker
    {all}
    onpick={(picked) => {
      open = false;
      onpick(picked);
    }}
    onclose={() => (open = false)}
  />
{/if}
