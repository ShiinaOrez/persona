import { test } from "node:test";
import assert from "node:assert/strict";
import { DesktopRinger, parseRing } from "../src/ring.js";
import type { RingDeps } from "../src/ring.js";

// A call ringing in the page rings the app (#21403): a notification with Answer and Decline, attention (the Dock or
// the taskbar) and the window in front without the keyboard; Answer and a click give it the keyboard, Decline does not;
// the ring stops when the page says so, when the person acts, or when the page goes.

function harness() {
  const log: string[] = [];
  let on: { action: (index: number) => void; click: () => void } | undefined;
  const deps: RingDeps = {
    notify: (n, handlers) => { log.push(`notify ${n.title} | ${n.body} | ${n.buttons.join("/")}`); on = handlers; return { close: () => void log.push("close") }; },
    attention: () => { log.push("attention"); return () => void log.push("attention off"); },
    showInactive: () => void log.push("show inactive"),
    focus: () => void log.push("focus"),
    send: (id, action) => void log.push(`send ${id} ${action}`),
  };
  return { ringer: new DesktopRinger(deps), log, on: () => on! };
}

const ring = { id: "call_ring", title: "Urgent call", body: "Cloud bill running away", answer: "Answer", decline: "Decline" };

test("what the page sends is kept to the bridge's shape", () => {
  assert.deepEqual(parseRing({ ...ring, extra: 1, body: "  two\n lines " }), { ...ring, body: "two lines" });
  assert.equal(parseRing({ ...ring, id: "../x" }), undefined);
  assert.equal(parseRing({ ...ring, answer: "" }), undefined);
  assert.equal(parseRing("ring"), undefined);
});

test("a ring shows the notification, asks for attention and shows the window without the keyboard", () => {
  const h = harness();
  h.ringer.ring(ring);
  assert.deepEqual(h.log, ["notify Urgent call | Cloud bill running away | Answer/Decline", "attention", "show inactive"]);
  assert.equal(h.ringer.size, 1);
  h.ringer.stop("call_ring");
  assert.deepEqual(h.log.slice(3), ["close", "attention off"]);
  assert.equal(h.ringer.size, 0);
  h.ringer.stop("call_ring"); // already stopped: nothing
  assert.equal(h.log.length, 5);
});

test("Answer and a click give the window the keyboard and tell the page; Decline only tells it", () => {
  for (const [act, want] of [[(o: { action: (i: number) => void }) => o.action(0), ["focus", "send call_ring answer"]], [(o: { action: (i: number) => void }) => o.action(1), ["send call_ring decline"]], [(o: { click: () => void }) => o.click(), ["focus", "send call_ring open"]]] as const) {
    const h = harness();
    h.ringer.ring(ring);
    act(h.on() as never);
    assert.deepEqual(h.log.slice(3), ["close", "attention off", ...want]);
    assert.equal(h.ringer.size, 0);
  }
});

test("the same call ringing again replaces its ring, and the page going stops them all", () => {
  const h = harness();
  h.ringer.ring(ring);
  h.ringer.ring(ring);
  h.ringer.ring({ ...ring, id: "call_other" });
  assert.equal(h.ringer.size, 2);
  assert.equal(h.log.filter((l) => l === "close").length, 1);
  h.ringer.stopAll();
  assert.equal(h.ringer.size, 0);
  assert.equal(h.log.filter((l) => l === "attention off").length, 3);
});

test("the island's Answer and Decline act as the notification's, and every change of the rings is told (#21418)", () => {
  const log: string[] = [];
  let told: string[][] = [];
  const deps: RingDeps = {
    notify: () => ({ close: () => void log.push("close") }),
    attention: () => () => void log.push("attention off"),
    showInactive: () => {},
    focus: () => void log.push("focus"),
    send: (id, action) => void log.push(`send ${id} ${action}`),
  };
  const ringer = new DesktopRinger(deps, rings => void told.push(rings.map(r => r.id)));
  ringer.ring(ring);
  ringer.ring({ ...ring, id: "call_two" });
  assert.deepEqual(told, [["call_ring"], ["call_ring", "call_two"]]);
  assert.deepEqual(ringer.now().map(r => r.id), ["call_ring", "call_two"]);
  told = [];
  ringer.act("call_two", "answer");
  assert.deepEqual(log, ["close", "attention off", "focus", "send call_two answer"]);
  assert.deepEqual(told, [["call_ring"]]);
  ringer.act("call_gone", "decline"); // not ringing: nothing
  assert.equal(log.length, 4);
});
