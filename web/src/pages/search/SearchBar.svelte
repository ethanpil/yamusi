<script lang="ts">
  // The search field with its scope: above every page, and on phones on the search page.
  import Menu, { type MenuItem } from '$lib/ui/Menu.svelte';
  import SearchField from '$lib/ui/SearchField.svelte';
  import { finder } from './finder.svelte';
  import { countIn, scopeNames, scopes, type Scope } from './scopes';
  import { maxLength, searching } from './searching.svelte';

  /** Above every page. Then an empty field goes back to the page before. */
  let { above = false }: { above?: boolean } = $props();

  function change(words: string) {
    if (!words && above && searching.open) searching.leave();
    // A space alone finds nothing, so it leaves the page as it is.
    else if (words.trim() || searching.text) searching.type(words);
  }

  function choose(scope: Scope | null) {
    searching.choose(scope);
    if (above || !searching.text) searching.field?.focus();
  }

  const { open, own, page, scope: current, text } = $derived(searching);
  const items = $derived<MenuItem[]>([
    ...(own && !open ? [{ label: own.name, checked: !!page, run: () => choose(null) }] : []),
    ...scopes.map((scope) => ({
      label: scopeNames[scope],
      detail: open && text && finder.result ? countIn(finder.result, scope) : undefined,
      checked: !page && scope === current,
      run: () => choose(scope),
    })),
  ]);

  function fieldKey(event: KeyboardEvent) {
    if (event.key !== 'ArrowDown' && event.key !== 'Enter') return;
    event.preventDefault();
    const first = document.querySelector<HTMLElement>('#found li :is(a, button:enabled)');
    if (first) first.focus();
    else if (event.key === 'Enter' && !above) searching.field?.blur(); // Hides the keyboard of a phone.
  }

  const busy = 'input:not([type=range], [type=checkbox]), textarea, select, dialog, [role=menu]';

  /** Not while someone types a slash somewhere, or something covers the page. */
  function shortcut(event: KeyboardEvent) {
    if (event.key !== '/' || event.ctrlKey || event.metaKey || event.altKey || event.defaultPrevented) return;
    if ((event.target as Element).closest?.(busy) || document.querySelector('dialog[open]')) return;
    event.preventDefault();
    searching.field?.focus();
    searching.field?.select();
  }
</script>

<svelte:window onkeydown={shortcut} />

<SearchField
  label="Search"
  placeholder="Search"
  value={text}
  maxlength={maxLength}
  onchange={change}
  onkeydown={fieldKey}
  bind:element={searching.field}
>
  {#snippet start()}
    <Menu label="Search in" text={page?.name ?? scopeNames[current]} {items} />
  {/snippet}
</SearchField>
