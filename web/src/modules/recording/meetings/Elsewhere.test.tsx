// @vitest-environment jsdom
// Meetings recorded on another device (docs/web/web.md "Meetings", Recorded elsewhere): the page asks the hub with
// `now=1` and shows each meeting but its own recording, with its device, name and Open; an older hub's answer without
// `now` shows nothing; and the confirm says which device records what before recording here too.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ElsewhereConfirm, ElsewhereRows, useRecordingsElsewhere, type RecordingNow } from "./Elsewhere";

const hub = vi.hoisted(() => ({ answer: {} as unknown, asked: [] as unknown[] }));
const nav = vi.hoisted(() => ({ to: [] as unknown[] }));
vi.mock("../../../lib/api", async (orig) => ({
  ...(await orig<typeof import("../../../lib/api")>()),
  api: vi.fn(async (path: string, init: unknown) => {
    hub.asked.push([path, init]);
    return hub.answer;
  }),
}));
vi.mock("../../../lib/router", async (orig) => ({ ...(await orig<typeof import("../../../lib/router")>()), navigate: (r: unknown) => void nav.to.push(r) }));

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLDivElement;
let root: Root;

const phone: RecordingNow = { id: "rec-phone", name: "Weekly product sync", device: "phone", started_at: new Date(Date.now() - 125_000).toISOString() };
const mine: RecordingNow = { id: "rec-here", name: "Meeting", device: "computer", started_at: new Date().toISOString() };

function Page({ own }: { own?: string }) {
  return <ElsewhereRows list={useRecordingsElsewhere(own)} />;
}

async function draw(own?: string) {
  await act(async () => root.render(<Page own={own} />));
  await act(async () => {});
  return host;
}

beforeEach(() => {
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
  hub.asked = [];
  nav.to = [];
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

describe("meetings recorded on another device", () => {
  it("shows each one but this page's own, with its device, name and Open", async () => {
    hub.answer = { now: [phone, mine] };
    const el = await draw("rec-here");
    expect(hub.asked[0]).toEqual(["/recordings", { query: { now: "1" } }]);
    const rows = el.querySelectorAll('[data-testid="meeting-elsewhere"] > div');
    expect(rows).toHaveLength(1);
    expect(rows[0].textContent).toContain("Weekly product sync");
    expect(rows[0].textContent).toContain("02:05");
    act(() => (el.querySelector('[data-testid="meeting-elsewhere-open"]') as HTMLElement).click());
    expect(nav.to).toEqual(["/kb/recordings/rec-phone"]);
  });

  it("shows nothing for an older hub's answer", async () => {
    hub.answer = { days: 14, recordings: [] };
    const el = await draw();
    expect(el.querySelector('[data-testid="meeting-elsewhere"]')).toBeNull();
  });

  it("asks before recording here, naming the device and the meeting", async () => {
    const start = vi.fn();
    await act(async () => root.render(<ElsewhereConfirm other={phone} onClose={() => {}} onStart={start} />));
    const dialog = document.body.textContent ?? "";
    expect(dialog).toContain("Weekly product sync");
    act(() => (document.querySelector('[data-testid="meeting-elsewhere-start"]') as HTMLElement).click());
    expect(start).toHaveBeenCalledOnce();
  });
});
