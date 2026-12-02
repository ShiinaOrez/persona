// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { getAsk, answerAsk } from "../../lib/node-ask";
import { toast } from "../../ui/atoms";
import { useDirectionClear } from "./useDirectionClear";

vi.mock("../../ui/atoms", async (original) => ({ ...await original<typeof import("../../ui/atoms")>(), toast: vi.fn() }));

const at = "2026-03-01T10:30:00Z";
const accepted = { phase: "accepted", epoch: 5, history: "after", clear_floor_seq: 8, clear_floor_at: at };
const confirmation = { code: "segment_confirmation_required", confirmation_token: "proof", state: { turn_id: "shown-turn", expires_at: at } };
let root: Root;
let controls: ReturnType<typeof useDirectionClear>;
let posts: Record<string, unknown>[];
let reads: number;
let replies: { status: number; body: Record<string, unknown> }[];
let eligible: boolean;
const onCleared = vi.fn();
const onRefresh = vi.fn();

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
function Probe({ enabled = true }: { enabled?: boolean }) {
  controls = useDirectionClear("example-computer", "example-direction", enabled, "before", onCleared, onRefresh);
  return null;
}

async function render(enabled = true) {
  await act(async () => root.render(<Probe enabled={enabled} />));
  await act(async () => { await vi.dynamicImportSettled(); });
}

beforeEach(() => {
  vi.useFakeTimers();
  vi.clearAllMocks();
  eligible = true;
  posts = [];
  reads = 0;
  replies = [];
  root = createRoot(document.createElement("div"));
  vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    if (String(input).endsWith("/segments?machine_id=example-computer")) {
      reads++;
      return Response.json({ epoch: 4, direction_clear: eligible });
    }
    expect(String(input)).toBe("/api/v1/assistant/conversations/example-direction/clear");
    expect(init?.method).toBe("POST");
    const body = JSON.parse(String(init?.body));
    posts.push(body);
    const reply = replies.shift()!;
    return Response.json({ operation_id: body.operation_id, ...reply.body }, { status: reply.status });
  }));
});
afterEach(() => {
  act(() => root.unmount());
  answerAsk();
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

it("does not read segments until the hub qualifies the conversation, and hides clear when the node is older", async () => {
  await render(false);
  expect(reads).toBe(0);
  expect(controls.available).toBe(false);
  eligible = false;
  await render();
  expect(reads).toBe(1);
  expect(controls.available).toBe(false);
});

it("confirms the shown turn and polls the same clear request until it is accepted", async () => {
  replies = [{ status: 409, body: confirmation }, { status: 202, body: { phase: "prepared" } }, { status: 200, body: accepted }];
  await render();
  expect(controls.available).toBe(true);
  let result: Promise<boolean>;
  await act(async () => { result = controls.clear(); await vi.dynamicImportSettled(); });
  expect(controls.busy).toBe(true);
  expect(posts).toHaveLength(1);
  const ask = getAsk();
  expect(ask?.kind === "confirm" && ask.body).toContain("shown-turn");
  await act(async () => {
    if (ask?.kind === "confirm") ask.resolve(true);
    await vi.advanceTimersByTimeAsync(3000);
  });
  expect(await result!).toBe(true);
  expect(posts).toEqual([
    { machine_id: "example-computer", operation_id: expect.any(String), expected_epoch: 4 },
    { ...posts[0], confirmation_token: "proof" },
    { ...posts[0], confirmation_token: "proof" },
  ]);
  expect(onCleared).toHaveBeenCalledWith({ epoch: 5, history: "after", clear_floor_seq: 8, clear_floor_at: at });
  expect(controls.busy).toBe(false);
});

it.each([
  ["segment_confirmation_expired", "确认已过期"],
  ["segment_turn_changed", "当前轮次已变化"],
  ["segment_interaction_pending", "待处理的问题或权限请求"],
])("refreshes after %s and refuses to clear", async (code, copy) => {
  replies = [{ status: 409, body: { code } }];
  await render();
  await act(async () => { expect(await controls.clear()).toBe(false); });
  await act(async () => { await vi.dynamicImportSettled(); });
  expect(reads).toBe(2);
  expect(onRefresh).toHaveBeenCalledOnce();
  expect(toast).toHaveBeenLastCalledWith(expect.stringContaining(copy), "error");
  expect(onCleared).not.toHaveBeenCalled();
  expect(getAsk()).toBeNull();
});
