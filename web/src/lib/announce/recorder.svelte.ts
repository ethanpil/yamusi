/** As long as the server takes, with some room for its own measurement. */
export const maxSeconds = 10 * 60 - 2;
/** How many moments the meter shows. */
export const meterBars = 32;
const sampleMs = 80;

/** What browsers can record, the best first. Safari gives MP4 and the others WebM. */
const formats = ['audio/webm;codecs=opus', 'audio/ogg;codecs=opus', 'audio/mp4'];

/** Why recording isn't possible. The message is ready to show to people. */
export class MicrophoneError extends Error {
  override name = 'MicrophoneError';
  constructor(
    message: string,
    /** Whether another try can work without going elsewhere. */
    readonly temporary = true,
  ) {
    super(message);
  }
}

/** Records with the microphone. */
export class Recorder {
  seconds = $state(0);
  /** How loud the last moments were, from 0 to 1, the latest last. */
  levels = $state.raw<number[]>([]);
  /** Runs if the recording ends by itself: it is too long, or somebody unplugged the microphone. */
  onend: () => void = () => {};

  #round = 0;
  #media: MediaRecorder | null = null;
  #chunks: Blob[] = [];
  #release = () => {};

  /** Resolves when it records. Returns false if cancel came first. */
  async start(): Promise<boolean> {
    this.cancel();
    const round = this.#round;
    this.seconds = 0;
    this.levels = [];
    const stream = await listen();
    const stop = () => stream.getTracks().forEach((track) => track.stop());
    if (round !== this.#round) {
      stop();
      return false;
    }
    try {
      const mimeType = formats.find((type) => MediaRecorder.isTypeSupported(type));
      const media = new MediaRecorder(stream, { mimeType });
      const chunks: Blob[] = [];
      media.ondataavailable = ({ data }) => chunks.push(data);
      media.start();
      const measure = meter(stream);
      const startedAt = performance.now();
      const timer = setInterval(() => {
        this.seconds = (performance.now() - startedAt) / 1000;
        this.levels = [...this.levels, measure.level()].slice(-meterBars);
        if (this.seconds >= maxSeconds) this.onend();
      }, sampleMs);
      for (const track of stream.getTracks()) track.onended = () => this.onend();
      this.#media = media;
      this.#chunks = chunks;
      this.#release = () => {
        clearInterval(timer);
        measure.close();
        stop();
      };
      return true;
    } catch {
      stop();
      throw new MicrophoneError("This browser can't record. Upload a file instead.", false);
    }
  }

  /** Ends the recording and returns it. */
  async stop(): Promise<Blob> {
    const media = this.#media;
    const chunks = this.#chunks;
    const type = media?.mimeType;
    // It stops by itself when the microphone is gone.
    if (media && media.state !== 'inactive') {
      const stopped = new Promise((resolve) => media.addEventListener('stop', resolve, { once: true }));
      media.stop();
      await stopped;
    }
    this.cancel();
    return new Blob(chunks, { type });
  }

  /** Ends the recording, if there is one, and forgets it. */
  cancel(): void {
    this.#round++;
    const media = this.#media;
    this.#media = null;
    if (media && media.state !== 'inactive') media.stop();
    this.#release();
    this.#release = () => {};
  }
}

async function listen(): Promise<MediaStream> {
  // Browsers leave it out on pages that aren't secure.
  if (!navigator.mediaDevices?.getUserMedia) {
    throw window.isSecureContext === false
      ? new MicrophoneError('Open yamusi over HTTPS to record. Or upload a file.', false)
      : new MicrophoneError("This browser can't record. Upload a file instead.", false);
  }
  try {
    return await navigator.mediaDevices.getUserMedia({ audio: true });
  } catch (error) {
    switch ((error as Error).name) {
      case 'NotAllowedError':
      case 'SecurityError':
        throw new MicrophoneError("The microphone is blocked. Allow it in your browser's settings.");
      case 'NotFoundError':
        throw new MicrophoneError('No microphone found. Connect one and try again.');
      default:
        throw new MicrophoneError("The microphone doesn't answer. Close other apps that use it.");
    }
  }
}

/** Measures how loud a stream is. Without a meter, recording works all the same. */
function meter(stream: MediaStream): { level: () => number; close: () => void } {
  try {
    const context = new AudioContext();
    void context.resume().catch(() => {});
    const analyser = context.createAnalyser();
    analyser.fftSize = 2048;
    context.createMediaStreamSource(stream).connect(analyser);
    const samples = new Uint8Array(analyser.fftSize);
    return {
      level: () => {
        analyser.getByteTimeDomainData(samples);
        const sum = samples.reduce((all, sample) => all + ((sample - 128) / 128) ** 2, 0);
        // Speech is between -50 and -10 dB.
        const loudness = 10 * Math.log10(sum / samples.length + 1e-9);
        return Math.min(Math.max((loudness + 50) / 40, 0), 1);
      },
      close: () => void context.close().catch(() => {}),
    };
  } catch {
    return { level: () => 0, close: () => {} };
  }
}
