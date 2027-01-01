<script lang="ts" generics="V extends string">
  // A few choices beside each other, of which one is on.
  interface Props {
    label: string;
    value: V;
    options: readonly { value: V; label: string }[];
    onchange: (value: V) => void;
  }

  let { label, value, options, onchange }: Props = $props();
  const id = $props.id();
</script>

<div role="radiogroup" aria-label={label}>
  {#each options as option (option.value)}
    <label class={{ on: option.value === value }}>
      <input
        type="radio"
        name={id}
        checked={option.value === value}
        onchange={() => onchange(option.value)}
      />
      {option.label}
    </label>
  {/each}
</div>

<style>
  div {
    display: flex;
    gap: 4px;
    padding: 4px;
    border-radius: 26px;
    background: var(--card);
  }

  label {
    position: relative;
    flex: 1;
    display: grid;
    place-items: center;
    min-height: var(--tap);
    border-radius: 22px;
    font-weight: var(--bold);
    cursor: pointer;
  }

  .on {
    color: var(--on-accent);
    background: var(--accent);
    box-shadow: var(--chosen);
  }

  input {
    position: absolute;
    inset: 0;
    margin: 0;
    opacity: 0;
    cursor: pointer;
  }

  label:has(:focus-visible) {
    outline: 3px solid var(--focus);
    outline-offset: 2px;
  }
</style>
