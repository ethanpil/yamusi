<script lang="ts">
  // Turns a setting on or off. The whole row is tappable.
  interface Props {
    label: string;
    /** Only for what people must know, such as what leaves the house. */
    detail?: string;
    /** Shows only the switch, where the label is already next to it. */
    bare?: boolean;
    on: boolean;
    disabled?: boolean;
    onchange: (on: boolean) => Promise<unknown>;
  }

  let { label, detail, bare = false, on, disabled = false, onchange }: Props = $props();
  const id = $props.id();
  /** What the person chose, until the server has it. */
  let chosen = $state<boolean | null>(null);

  async function change(event: Event & { currentTarget: HTMLInputElement }) {
    chosen = event.currentTarget.checked;
    try {
      await onchange(chosen);
    } finally {
      chosen = null;
    }
  }
</script>

<label>
  {#if !bare}
    <span class="text">
      <strong>{label}</strong>
      {#if detail}<span id={`${id}-detail`} class="muted">{detail}</span>{/if}
    </span>
  {/if}
  <input
    type="checkbox"
    role="switch"
    aria-label={label}
    aria-describedby={detail ? `${id}-detail` : undefined}
    {disabled}
    checked={chosen ?? on}
    onchange={change}
  />
  <span class="track" aria-hidden="true"></span>
</label>

<style>
  label {
    position: relative;
    display: flex;
    align-items: center;
    gap: 16px;
    min-height: 52px;
    cursor: pointer;
  }

  .text {
    flex: 1;
  }

  strong {
    display: block;
    line-height: 1.2;
  }

  .muted {
    display: block;
    margin-top: 2px;
    font-size: var(--size-s);
    line-height: 1.3;
  }

  input {
    position: absolute;
    inset: 0;
    width: 100%;
    height: 100%;
    margin: 0;
    opacity: 0;
    cursor: pointer;
  }

  .track {
    flex: none;
    width: 52px;
    height: 32px;
    padding: 4px;
    border: 2px solid var(--line);
    border-radius: 16px;
  }

  .track::before {
    content: '';
    display: block;
    width: 20px;
    height: 20px;
    border-radius: 50%;
    background: var(--line);
    transition: transform 0.15s;
  }

  input:checked + .track {
    border-color: var(--accent-text);
    background: var(--accent);
  }

  input:checked + .track::before {
    background: var(--on-accent);
    transform: translateX(20px);
  }

  input:focus-visible + .track {
    outline: 3px solid var(--focus);
    outline-offset: 2px;
  }

  input:disabled + .track {
    opacity: 0.5;
  }
</style>
