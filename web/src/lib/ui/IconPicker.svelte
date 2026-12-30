<script lang="ts">
  import type { IconName } from '$lib/api/types';
  import { icons } from '$lib/icons';
  import Icon from './Icon.svelte';

  interface Props {
    value: IconName;
    /** Offers the icon of receivers, too. */
    receiver?: boolean;
  }

  let { value = $bindable(), receiver = false }: Props = $props();
  const id = $props.id();
  const names = $derived(
    (Object.keys(icons) as IconName[]).filter((name) => receiver || name !== 'Receiver'),
  );
</script>

<div class="icons" role="radiogroup" aria-label="Icon">
  {#each names as name (name)}
    <label class={{ on: value === name }}>
      <input type="radio" name={id} value={name} bind:group={value} />
      <Icon d={icons[name]} size={26} />
      <span>{name}</span>
    </label>
  {/each}
</div>

<style>
  .icons {
    display: grid;
    grid-template-columns: repeat(4, minmax(0, 1fr));
    grid-auto-rows: 54px;
    gap: 6px;
    max-height: min(354px, 40dvh);
    padding: 3px;
    overflow-y: auto;
  }

  label {
    position: relative;
    display: flex;
    flex-direction: column;
    align-items: center;
    justify-content: center;
    border: 2px solid transparent;
    border-radius: 12px;
    background: var(--panel);
    font-size: 13px;
    line-height: 1.2;
    cursor: pointer;
  }

  .on {
    border-color: var(--strong);
    background: var(--picked);
    color: var(--on-picked);
  }

  input {
    position: absolute;
    inset: 0;
    margin: 0;
    opacity: 0;
    cursor: pointer;
  }

  label:focus-within:has(:focus-visible) {
    outline: 3px solid var(--focus);
  }
</style>
