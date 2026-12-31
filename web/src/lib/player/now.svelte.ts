import { actions } from '../actions.svelte';
import { facts } from '../format';
import { detailOf, titleOf } from '../house.svelte';
import { player } from '../player.svelte';
import { selection } from '../selection.svelte';

/** What the player shows about the selected zones, in words. */
class Now {
  /** Something is on its way to the selected zones. */
  starting: boolean = $derived.by(
    () => !!actions.starting && selection.is(actions.starting.zoneIds),
  );
  #offer = $derived(player.streams.length ? null : player.resumable);
  /** The music to picture, also if it gave way to something and can be resumed. */
  item = $derived(this.starting ? null : (player.stream?.now ?? this.#offer?.now ?? null));

  title: string = $derived.by(() => {
    if (this.starting) return actions.starting?.title ?? '';
    if (this.item) return titleOf(this.item);
    const { length } = player.streams;
    return length ? `${length} things playing` : 'Nothing playing';
  });

  /** Something is wrong, so detail says what. */
  problem: string = $derived(this.starting ? '' : (player.stream?.error ?? ''));

  detail: string = $derived.by(() => {
    if (this.starting) return 'Starting…';
    if (this.problem) return this.problem;
    if (this.#offer) return this.#offer.reason;
    // Some stations take many seconds, and some never answer.
    if (player.stream?.state === 'loading' && this.item?.kind === 'station') return 'Connecting…';
    if (this.item) return detailOf(this.item);
    return facts(...player.streams.map((stream) => titleOf(stream.now)));
  });

  /** The same with the album, if there is one to add. */
  longDetail: string = $derived.by(() => {
    const { item, detail } = this;
    if (item?.kind !== 'track' || detail !== detailOf(item)) return detail;
    return item.album === detail || item.album === this.title ? detail : facts(detail, item.album);
  });
}

export const now = new Now();
