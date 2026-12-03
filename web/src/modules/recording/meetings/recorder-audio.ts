// What a meeting recorded in this browser hears (docs/web/web.md "Meetings"): this computer's microphone, and with a
// shared browser tab or screen that one's sound too, mixed into one 16 kHz mono PCM16 stream, the meeting audio
// socket's format (docs/assistant/meeting-minutes.md "Audio from the phone"). The share is asked for first, inside the
// click that starts the meeting (a browser lets a page ask only then); the microphone after it.
import { computeRmsLevel, downsampleToPcm16 } from "../../../views/chat/dictation-hub";

/** Where the meeting's sound comes from: the microphone only (a meeting in the room), a browser tab with the microphone
 *  (a meeting in a web page), or the whole screen with the microphone (a meeting app; its sound where the browser
 *  shares it). */
export type MeetingSource = "mic" | "tab" | "screen";

export interface MeetingAudio {
  /** The shared tab's or screen's sound is in the mix (false: the browser shared no sound, or the microphone only). */
  readonly shared: boolean;
  /** Starts handing `frame` the sound as 16 kHz PCM16, with its level (0–1). */
  start(frame: (pcm: Int16Array, level: number) => void): Promise<void>;
  /** While paused nothing is handed on. */
  pause(on: boolean): void;
  /** The share was stopped from the browser's own bar (the microphone goes on). */
  onShareEnded(l: () => void): void;
  /** One frame of the shared tab or screen as it shows now (a meeting photo); null without a picture shared. */
  grab?(): Promise<ImageBitmap | null>;
  close(): void;
}

const WORKLET = `class PersonaMeeting extends AudioWorkletProcessor { process(inputs) { if (inputs[0]?.[0]) this.port.postMessage(inputs[0][0]); return true; } } registerProcessor('persona-meeting', PersonaMeeting)`;

/** Opens what source records. Call it inside the click: it asks for the share before anything is awaited. */
export async function openMeetingAudio(source: MeetingSource): Promise<MeetingAudio> {
  const sharing =
    source === "mic"
      ? null
      : navigator.mediaDevices.getDisplayMedia({ video: true, audio: true, ...(source === "tab" ? { preferCurrentTab: false, selfBrowserSurface: "exclude" } : {}) } as DisplayMediaStreamOptions);
  const display = sharing ? await sharing : null;
  let mic: MediaStream;
  try {
    mic = await navigator.mediaDevices.getUserMedia({ audio: { echoCancellation: true, noiseSuppression: true, autoGainControl: true } });
  } catch (e) {
    display?.getTracks().forEach((t) => t.stop());
    throw e;
  }
  const sharedTrack = display?.getAudioTracks()[0] ?? null;
  let context: AudioContext | null = null;
  let paused = false;
  let closed = false;
  const ended: (() => void)[] = [];
  const picture = display?.getVideoTracks()[0] ?? null;
  picture?.addEventListener("ended", () => ended.forEach((l) => l()));
  let video: HTMLVideoElement | null = null;
  const close = () => {
    closed = true;
    if (video) video.srcObject = null;
    mic.getTracks().forEach((t) => t.stop());
    display?.getTracks().forEach((t) => t.stop());
    if (context) void context.close().catch(() => {});
  };
  return {
    shared: Boolean(sharedTrack),
    onShareEnded: (l) => void ended.push(l),
    pause: (on) => void (paused = on),
    close,
    grab: async () => {
      if (!picture || picture.readyState !== "live") return null;
      const Capture = (globalThis as unknown as { ImageCapture?: new (t: MediaStreamTrack) => { grabFrame(): Promise<ImageBitmap> } }).ImageCapture;
      if (Capture) {
        try {
          return await new Capture(picture).grabFrame();
        } catch {
          // a frame from a video element below
        }
      }
      if (!video) {
        video = document.createElement("video");
        video.muted = true;
        video.playsInline = true;
        video.srcObject = new MediaStream([picture]);
      }
      const v = video;
      await v.play();
      if (v.readyState < 2) await new Promise((r) => v.addEventListener("loadeddata", r, { once: true }));
      return createImageBitmap(v);
    },
    start: async (frame) => {
      if (closed) return;
      const ctx = new AudioContext();
      context = ctx;
      const mix = ctx.createGain();
      ctx.createMediaStreamSource(mic).connect(mix);
      if (sharedTrack) ctx.createMediaStreamSource(new MediaStream([sharedTrack])).connect(mix);
      const url = URL.createObjectURL(new Blob([WORKLET], { type: "text/javascript" }));
      try {
        await ctx.audioWorklet.addModule(url);
      } finally {
        URL.revokeObjectURL(url);
      }
      if (closed) return;
      const node = new AudioWorkletNode(ctx, "persona-meeting");
      node.port.onmessage = (e) => {
        if (paused) return;
        const data = e.data as Float32Array;
        frame(downsampleToPcm16(data, ctx.sampleRate), computeRmsLevel(data));
      };
      // the worklet writes nothing to its output: the meeting is never played back through the speaker
      mix.connect(node).connect(ctx.destination);
      await ctx.resume();
    },
  };
}
