const key = 'yamusi-finish-song';

/** Whether timed sleep timers wait for the end of the song. This browser remembers it. */
class FinishSong {
  on = $state(read());

  set(on: boolean): void {
    this.on = on;
    try {
      if (on) localStorage.setItem(key, 'yes');
      else localStorage.removeItem(key);
    } catch {
      // Storage is blocked. The choice lasts until the page closes.
    }
  }
}

function read(): boolean {
  try {
    return localStorage.getItem(key) === 'yes';
  } catch {
    return false;
  }
}

export const finishSong = new FinishSong();
