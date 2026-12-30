<script lang="ts">
  // Asks for the name of a playlist.
  import { maxName } from '$lib/playlists.svelte';
  import FieldDialog from '../settings/FieldDialog.svelte';

  interface Props {
    title: string;
    value?: string;
    action: string;
    onsave: (name: string) => Promise<unknown>;
    onclose: () => void;
  }

  let props: Props = $props();
</script>

<!-- Typing replaces the suggested name. -->
<FieldDialog
  {...props}
  label="Name"
  required="Enter a name."
  input={{ maxlength: maxName, autofocus: true, onfocus: (event) => event.currentTarget.select() }}
/>
