// Makes announcements: record or upload, listen, then play or save. AnnounceDialog shows the steps.
import { actions } from '../actions.svelte';
import { api, ApiError, call } from '../api/client';
import type { Announcement } from '../api/types';
import { upload } from '../api/upload';
import { cut } from '../bidi';
import { questions } from '../questions.svelte';
import { selection } from '../selection.svelte';
import { toasts } from '../toasts.svelte';
import { preview } from './preview.svelte';
import { MicrophoneError, Recorder } from './recorder.svelte';

/** As much as the server takes. */
const maxBytes = 50 * 1024 * 1024;
/** As long as the server allows. */
const maxName = 100;
/** A press that is shorter is a tap. */
const holdMs = 400;
/** A longer recording isn't thrown away without a question if someone taps beside the dialog. */
const worthAsking = 3;

type Step =
  | 'closed'
  /** Waits for the microphone. */
  | 'starting'
  | 'recording'
  /** The microphone doesn't work. */
  | 'silent'
  | 'sending'
  | 'failed'
  | 'review';

export class Announcer {
  step = $state<Step>('closed');
  /** It plays right after the recording, without a review. */
  quick = $state(false);
  /** Someone holds the button, and letting go sends it. */
  held = $state(false);
  /** It began with a finger or a mouse, and not with the keyboard. */
  pressed = $state(false);
  /** Where it will play. Empty to ask. */
  zoneIds = $state.raw<string[]>([]);
  /** Why the microphone or the upload failed. */
  problem = $state('');
  /** Whether the same thing can work the next time. */
  again = $state(true);
  /** How much is sent, from 0 to 1. */
  progress = $state(0);
  clip = $state.raw<Announcement | null>(null);
  /** How loud to play it, or undefined for the usual volume of each zone. It lasts as long as the recording. */
  volume = $state<number>();
  /** Messages up to this ID have nothing to do with this announcement. */
  since = $state(0);
  /** What the dialog for the name saves. */
  naming = $state.raw<Announcement | null>(null);
  /** What to suggest as its name. */
  suggested = $state('');
  recorded = $state(true);

  readonly recorder: Recorder;
  #file: Blob | null = null;
  /** Whether it plays once it is sent. */
  #plays = false;
  /** The question whether to throw it away, until someone answers. */
  #asking: Promise<unknown> | null = null;
  #request: AbortController | null = null;
  #heldAt = 0;
  /** Counts what people start, so that late answers to older things change nothing. */
  #round = 0;

  constructor(recorder = new Recorder()) {
    this.recorder = recorder;
    recorder.onend = () => {
      if (this.step === 'recording') void this.finish(false); // Nobody said that it should play.
    };
  }

  /** Starts to record. With quick, it plays in the selected zones afterward. */
  async record({ quick = this.quick, held = false } = {}): Promise<void> {
    if (['starting', 'recording', 'sending'].includes(this.step)) return;
    this.#forget();
    const round = ++this.#round;
    this.quick = quick;
    this.held = this.pressed = held;
    this.#heldAt = performance.now();
    this.recorded = true;
    this.suggested = '';
    // They stay the ones that the dialog names, whatever happens meanwhile.
    this.zoneIds = selection.musicIds;
    this.step = 'starting';
    try {
      if (await this.recorder.start()) this.step = 'recording';
    } catch (error) {
      if (round !== this.#round) return;
      this.problem = (error as Error).message;
      this.again = !(error instanceof MicrophoneError) || error.temporary;
      this.step = 'silent';
    }
  }

  /** The person let go of the button. After a tap, or a question for permission, it goes on until "Send". */
  release(): void {
    if (!this.held) return;
    this.held = false;
    if (this.step === 'recording' && performance.now() - this.#heldAt >= holdMs) void this.finish(true);
  }

  /** Something else ended the press, so nobody said that it should play. */
  loosen(): void {
    this.held = false;
  }

  /** Ends the recording. It plays at once, or people listen to it first. */
  async finish(play: boolean): Promise<void> {
    if (this.step !== 'recording') return;
    const round = this.#round;
    this.held = false;
    this.step = 'sending';
    this.progress = 0;
    const file = await this.recorder.stop();
    if (round === this.#round) await this.#send(file, play);
  }

  /** Uploads an audio file, then people can listen to it. */
  async upload(file: File): Promise<void> {
    if (['recording', 'sending'].includes(this.step)) return;
    this.#forget();
    this.#round++;
    this.recorder.cancel();
    this.quick = false;
    this.recorded = false;
    this.zoneIds = selection.musicIds;
    this.suggested = cut(file.name.replace(/\.[^.]*$/, ''), maxName);
    if (file.size > maxBytes) {
      this.#fail('This file is too large. Choose one up to 50 MB.', false);
      return;
    }
    await this.#send(file, false);
  }

  /** Sends it again after a failure. */
  async retry(): Promise<void> {
    if (this.step === 'failed' && this.#file) await this.#send(this.#file, this.#plays);
  }

  /** Plays what was recorded or uploaded, without saving it. */
  async play(): Promise<void> {
    const { clip, volume } = this;
    if (!clip) return;
    const round = ++this.#round;
    preview.stop();
    // The dialog closes, and comes back after the message about what went wrong.
    this.since = toasts.latest;
    this.clip = null;
    this.step = 'closed';
    const played = await actions.announce(clip, {
      volume,
      zoneIds: this.zoneIds,
      action: { label: 'Save', run: () => (this.naming = clip) },
    });
    if (played || round !== this.#round) return;
    // Nothing is lost if people cancel, or if the receiver doesn't answer.
    this.clip = clip;
    this.step = 'review';
  }

  async save(name: string): Promise<void> {
    const saved = this.naming;
    if (!saved) return;
    const params = { path: { id: saved.id } };
    try {
      await call(api.PATCH('/api/v1/announcements/{id}', { params, body: { name } }));
    } catch (error) {
      if (error instanceof ApiError && error.status === 404) {
        throw new Error('This recording is gone. Record it again.', { cause: error });
      }
      throw error;
    }
    toasts.show('Announcement saved');
    if (this.clip?.id !== saved.id) return;
    this.clip = null;
    this.close();
  }

  /** For a tap beside the dialog and Escape, which can happen by accident. */
  async leave(): Promise<void> {
    const round = this.#round;
    const worth =
      this.step === 'recording'
        ? this.recorder.seconds > worthAsking
        : ['sending', 'review', 'failed'].includes(this.step);
    if (this.recorded && worth) {
      const asking = questions.ask({
        title: 'Discard this recording?',
        body: "This can't be undone.",
        options: [{ id: 'discard', label: 'Discard recording' }],
      });
      this.#asking = asking;
      const answer = await asking;
      if (this.#asking === asking) this.#asking = null;
      if (!answer || round !== this.#round) return;
    }
    this.close();
  }

  /** Ends everything and forgets what wasn't saved. */
  close(): void {
    this.#round++;
    this.recorder.cancel();
    this.#forget();
    this.held = false;
    this.step = 'closed';
  }

  async #send(file: Blob, play: boolean): Promise<void> {
    const round = this.#round;
    const request = new AbortController();
    this.#file = file;
    this.#plays = play;
    this.#request = request;
    this.progress = 0;
    this.step = 'sending';
    try {
      const clip = await upload<Announcement>('/api/v1/announcements', file, {
        signal: request.signal,
        onprogress: (part) => (this.progress = part),
      });
      if (round !== this.#round) return;
      this.clip = clip;
      if (play) await this.#asking; // It must not play while someone may throw it away.
      if (round !== this.#round) return;
      if (play) await this.play();
      else this.step = 'review';
    } catch (error) {
      if (round !== this.#round) return;
      const status = error instanceof ApiError ? error.status : 0;
      // People see this once they signed in again. After 422, sending the same file again is no use.
      const problem = status === 401 ? 'Your sign-in ended. Send it again.' : (error as Error).message;
      this.#fail(problem, status !== 422);
    }
  }

  #fail(problem: string, again: boolean): void {
    this.problem = problem;
    this.again = again;
    this.step = 'failed';
  }

  #forget(): void {
    preview.stop();
    this.#request?.abort();
    this.#request = null;
    this.#file = null;
    this.volume = undefined;
    this.since = toasts.latest;
    const { clip } = this;
    this.clip = null;
    // Without this, the server deletes it an hour later. The form for its name can outlive the dialog, such as after Back.
    if (clip && clip !== this.naming) {
      const params = { path: { id: clip.id } };
      void call(api.DELETE('/api/v1/announcements/{id}', { params })).catch(() => {});
    }
  }
}

export const announcer = new Announcer();
