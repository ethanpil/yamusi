/** What Chrome and others send if they can install the app. TypeScript doesn't know it. */
interface InstallEvent extends Event {
  prompt(): Promise<{ outcome: 'accepted' | 'dismissed' }>;
}

/** Puts the app on the home screen, where the browser can do it. */
class Install {
  #event = $state.raw<InstallEvent | null>(null);
  /** Only Safari has this property, and only iPhones and iPads have touch. There, people must do it themselves. */
  readonly byHand = 'standalone' in navigator && !navigator.standalone && navigator.maxTouchPoints > 0;
  possible: boolean = $derived(this.byHand || this.#event !== null);

  /** Call it before the app shows, because the event comes once. */
  start(): void {
    window.addEventListener('beforeinstallprompt', (event) => {
      event.preventDefault(); // Settings has a button instead of the browser's own bar.
      this.#event = event as InstallEvent;
    });
    window.addEventListener('appinstalled', () => (this.#event = null));
    // Browsers allow this only over HTTPS, and on the computer that runs yamusi.
    if (import.meta.env.PROD && 'serviceWorker' in navigator) {
      navigator.serviceWorker.register('/sw.js').catch(() => {
        // Then the browser's own page says that yamusi can't be reached.
      });
    }
  }

  async ask(): Promise<void> {
    const event = this.#event;
    this.#event = null; // It works only once. The browser sends another one if people say no.
    await event?.prompt();
  }
}

/** Exported for tests. */
export { Install };

export const install = new Install();
