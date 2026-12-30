import { router } from '../router.svelte';

/** Whether the full player is open. It closes when someone goes to a page, because it would cover it. */
class PlayerView {
  #visit = $state<number | null>(null);

  get open(): boolean {
    return this.#visit === router.visits;
  }

  set open(open: boolean) {
    this.#visit = open ? router.visits : null;
  }
}

export const playerView = new PlayerView();
