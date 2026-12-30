<script lang="ts">
  // What a schedule or a scene starts. The picker isn't in here, because Enter in its search would send the form.
  import type { Content } from '$lib/automation.svelte';
  import { iconOf, labelOf } from './kinds';
  import Part from './Part.svelte';
  import Picked from './Picked.svelte';

  interface Props {
    content: Content | null;
    problem?: string;
    /** Opens the picker. */
    onclick: () => void;
    /** Without it, there must be something. */
    onremove?: () => void;
  }

  let { content, problem, onclick, onremove }: Props = $props();
</script>

<Part label="Play" {problem}>
  <Picked
    action={onremove ? 'Nothing' : 'Choose what to play'}
    icon={content ? iconOf(content) : undefined}
    title={content?.title}
    detail={content ? labelOf(content) : undefined}
    onremove={content ? onremove : undefined}
    {onclick}
  />
</Part>
