<script lang="ts">
  // Talks to the selected zones. Hold it while talking, or tap it and then tap Send.
  import { glyphs } from '../ui/glyphs';
  import Icon from '../ui/Icon.svelte';
  import { announcer } from './announcer.svelte';

  /** How far a finger must move before it counts as pointing at a button in the dialog. */
  const movedPx = 24;
  let press: { id: number; x: number; y: number } | null = null;

  function down(event: PointerEvent) {
    if (event.button !== 0 || !event.isPrimary) return;
    press = { id: event.pointerId, x: event.clientX, y: event.clientY };
    void announcer.record({ quick: true, held: true });
  }

  function up(event: PointerEvent) {
    if (event.pointerId !== press?.id) return;
    const moved = Math.hypot(event.clientX - press.x, event.clientY - press.y) > movedPx;
    press = null;
    const under = moved && document.elementFromPoint(event.clientX, event.clientY);
    const other = under && under.closest<HTMLButtonElement>('dialog button');
    if (other && announcer.held) {
      announcer.loosen();
      other.click(); // Such as Cancel.
    } else {
      announcer.release();
    }
  }

  function cancel(event: PointerEvent) {
    if (event.pointerId !== press?.id) return;
    press = null;
    announcer.loosen();
  }

  /** From the keyboard or a screen reader. After a press, it has started already. */
  function click() {
    if (announcer.step === 'closed') void announcer.record({ quick: true });
  }
</script>

<!-- On the window, because the dialog covers the button while someone holds it. -->
<svelte:window onpointerupcapture={up} onpointercancelcapture={cancel} />

<button
  type="button"
  aria-label="Announce"
  title="Announce"
  aria-haspopup="dialog"
  onpointerdown={down}
  onclick={click}
  oncontextmenu={(event) => event.preventDefault()}
>
  <Icon d={glyphs.microphone} size={22} stroke={2} /><span>Announce</span>
</button>

<style>
  button {
    flex: none;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    gap: 6px;
    min-height: var(--tap);
    padding: 6px 16px 6px 12px;
    border: 2px solid currentColor;
    border-radius: 24px;
    background: none;
    font-weight: var(--bold);
    /* A long press must do nothing else. */
    touch-action: none;
    user-select: none;
    -webkit-user-select: none;
    -webkit-touch-callout: none;
  }

  /* A narrow bar has no room for the word. */
  @media (max-width: 1199px) {
    span {
      display: none;
    }

    button {
      width: 48px;
      height: 48px;
      padding: 0;
    }
  }
</style>
