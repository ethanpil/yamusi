import type { Announcement } from '../api/types';
import { toasts } from '../toasts.svelte';

/** Plays one announcement at a time on this device, and in no zone. */
class Preview {
  /** The announcement that plays here, or empty. */
  id = $state('');
  /** How far it is, in seconds. */
  at = $state(0);
  #audio: HTMLAudioElement | null = null;

  toggle({ id, audioUrl }: Announcement, from = 0): void {
    if (this.id === id) this.stop();
    else this.play({ id, audioUrl }, from);
  }

  play({ id, audioUrl }: Pick<Announcement, 'id' | 'audioUrl'>, from = 0): void {
    this.stop();
    const audio = new Audio(audioUrl);
    this.#audio = audio;
    this.id = id;
    this.at = from;
    if (from) audio.onloadedmetadata = () => (audio.currentTime = from);
    audio.ontimeupdate = () => (this.at = audio.currentTime);
    audio.onended = () => this.stop();
    audio.play().catch((error: Error) => {
      // Stopping it before it starts is an error, too.
      if (audio !== this.#audio || error.name === 'AbortError') return;
      this.stop();
      toasts.show("Can't play this here. Reload the page and try again.", { tone: 'error' });
    });
  }

  seek(at: number): void {
    this.at = at;
    if (this.#audio) this.#audio.currentTime = at;
  }

  stop(): void {
    const audio = this.#audio;
    this.#audio = null;
    this.id = '';
    this.at = 0;
    if (!audio) return;
    audio.ontimeupdate = audio.onended = null;
    audio.pause();
    audio.removeAttribute('src');
    audio.load(); // Ends the download.
  }
}

export const preview = new Preview();
