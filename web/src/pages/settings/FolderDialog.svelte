<script lang="ts">
  // Picks a folder on the server, by tapping through its folders or by typing its path.
  import { isolated } from '$lib/bidi';
  import { tick } from 'svelte';
  import { api, call } from '$lib/api/client';
  import { mounted } from '$lib/mounted';
  import Button from '$lib/ui/Button.svelte';
  import Dialog from '$lib/ui/Dialog.svelte';
  import Icon from '$lib/ui/Icon.svelte';
  import Field from './Field.svelte';
  import { drawings } from './glyphs';
  import { nameOf, parentOf } from './paths';

  interface Props {
    title: string;
    /** Starts in the folder that holds this one. */
    beside?: string;
    /** The dialog closes afterward, unless it throws. Then it shows why. */
    onsave: (path: string) => Promise<unknown>;
    onclose: () => void;
  }

  let { title, beside = '', onsave, onclose }: Props = $props();

  interface Listing {
    path: string;
    name: string;
    parent?: string;
    directories: { name: string; path: string }[];
  }

  const id = $props.id();
  const here = mounted();
  let listing = $state.raw<Listing | null>(null);
  let path = $state('');
  let problem = $state('');
  let busy = $state(false);
  let list = $state<HTMLElement>();
  let field = $state<HTMLInputElement>();
  /** Goes up with every request, because answers can overtake each other. */
  let round = 0;

  /** Whether the field names another folder. Spaces around it are mistakes, unless the folder has them. */
  const typed = $derived(listing !== null && ![path, path.trim()].includes(listing.path));

  async function open(goal: string): Promise<boolean> {
    const mine = ++round;
    problem = '';
    try {
      const found = await call(
        api.GET('/api/v1/library/directories', { params: { query: { path: goal } } }),
      );
      if (mine !== round) return false;
      listing = found;
      path = found.path;
      list?.scrollTo({ top: 0 });
      await tick();
      field?.scrollTo({ left: field.scrollWidth }); // The end of a long path matters most.
      return true;
    } catch (error) {
      if (mine === round) problem = (error as Error).message;
      return false;
    }
  }

  // A folder that was moved or a share that is off can't be opened, so start at the top then.
  void (async () => {
    const start = parentOf(beside);
    if (!(await open(start)) && start && !listing) await open('');
  })();

  async function save(event: SubmitEvent) {
    event.preventDefault();
    if (busy) return;
    if (typed) {
      await open(path.trim()); // Shows what is there first, because people mistype paths.
      return;
    }
    busy = true;
    problem = '';
    try {
      await onsave(listing?.path ?? path.trim());
      if (here()) onclose();
    } catch (error) {
      problem = (error as Error).message;
    } finally {
      busy = false;
    }
  }
</script>

{#snippet folder(icon: string, name: string, goal: string)}
  <li>
    <button type="button" onclick={() => open(goal)}>
      <Icon d={icon} size={22} /><span dir="auto">{name}</span>
    </button>
  </li>
{/snippet}

<Dialog open {title} {onclose}>
  <form {id} onsubmit={save} novalidate>
    <Field
      label="Folder path"
      dir="ltr"
      autocapitalize="none"
      spellcheck={false}
      maxlength={4096}
      {problem}
      bind:value={path}
      bind:element={field}
      oninput={() => (problem = '')}
    />
    <ul aria-label="Folders" bind:this={list}>
      {#if listing}
        {#if listing.parent !== undefined}
          {@render folder(drawings.up, 'Folder above', listing.parent)}
        {/if}
        {#each listing.directories as directory (directory.path)}
          {@render folder(drawings.folder, directory.name, directory.path)}
        {:else}
          <li class="none">No folders inside</li>
        {/each}
      {/if}
    </ul>
  </form>
  {#snippet actions()}
    <Button variant="primary" type="submit" form={id} {busy} disabled={!path.trim()}>
      <span class="action">{typed ? 'Open folder' : `Use ${isolated(listing?.name || nameOf(path)) || 'folder'}`}</span>
    </Button>
    <Button variant="plain" onclick={onclose}>Cancel</Button>
  {/snippet}
</Dialog>

<style>
  form {
    display: flex;
    flex-direction: column;
    gap: 10px;
  }

  ul {
    height: min(300px, 36dvh); /* Always the same, so that the buttons stay in place. */
    margin: 0;
    padding: 4px;
    border-radius: 12px;
    background: var(--panel);
    overflow-y: auto;
    list-style: none;
  }

  button {
    display: flex;
    align-items: center;
    gap: 10px;
    width: 100%;
    min-height: var(--tap);
    padding: 4px 10px;
    border: 0;
    border-radius: 10px;
    background: none;
    text-align: left;
    overflow-wrap: anywhere;
  }

  button :global(svg) {
    flex: none;
  }

  button span {
    min-width: 0;
  }

  button:focus-visible {
    outline-offset: -3px;
  }

  @media (hover: hover) {
    button:hover {
      background: var(--card);
    }
  }

  .none {
    padding: 12px 10px;
    color: var(--muted);
  }

  .action {
    overflow-wrap: anywhere;
  }
</style>
