<script lang="ts">
  // Asks for the name of an announcement.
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

<FieldDialog
  {...props}
  label="Name"
  required="Enter a name."
  input={{ maxlength: 100, autofocus: true, onfocus: (event) => event.currentTarget.select() }}
/>
