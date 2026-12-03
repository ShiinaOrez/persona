// @vitest-environment jsdom
// A sent bubble folds its comments into one "N comments" chip (2026-12-02): a resting pointer opens the card of every
// comment and leaving both closes it, a click pins it until a press outside or Escape, and a jump closes it.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { t } from "../../i18n";
import { splitQuotes } from "../../lib/drafts";
import { QuoteStack } from "./Quote";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const comment = (n: number, words: string, note: string) => ["Comment " + n, "Selected text:", `> ${words}`, "", note].map((l) => `> ${l}`).join("\n");
const TEXT = [comment(1, "The first passage.", "First note."), comment(2, "The second passage.", "Second note."), "What I typed."].join("\n\n");

let host: HTMLDivElement;
let root: Root;
beforeEach(() => {
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
  vi.useRealTimers();
});

const chip = () => host.querySelector<HTMLButtonElement>("[data-sent-comments-chip]")!;
const card = () => document.querySelector<HTMLElement>("[data-sent-comments-popover]");
const pointer = (el: Element, type: string, pointerType = "mouse") =>
  act(() => void el.dispatchEvent(new PointerEvent(type, { bubbles: true, pointerType, relatedTarget: document.body })));
// a jump back closes the card too: FileViewer.comments.test.tsx clicks one from a sent file comment
const render = async () => {
  const blocks = splitQuotes(TEXT)!.quotes;
  await act(async () => root.render(<QuoteStack blocks={blocks} />));
  // its face is drawn at once; the chip that opens comes with its card's module
  await vi.waitFor(() => expect(host.querySelector("[data-sent-comments-live]")).not.toBeNull());
};

describe("SentCommentsChip", () => {
  it("draws one chip for all comments instead of a card each", async () => {
    await render();
    expect(host.querySelectorAll("[data-sent-comments-chip]")).toHaveLength(1);
    expect(host.querySelector("[data-comment-block]")).toBeNull();
    expect(chip().textContent).toContain(t("chat-comments.count", { count: 2 }));
    expect(chip().getAttribute("aria-expanded")).toBe("false");
    expect(chip().getAttribute("aria-haspopup")).toBe("dialog");
  });

  it("opens on a resting mouse pointer and closes once it leaves both the chip and the card", async () => {
    vi.useFakeTimers();
    await render();
    pointer(chip(), "pointerover");
    expect(card()).toBeNull();
    await act(async () => { await vi.advanceTimersByTimeAsync(200); });
    vi.useRealTimers();
    await vi.waitFor(() => expect(card()).not.toBeNull());
    expect(chip().getAttribute("aria-expanded")).toBe("true");
    expect([...card()!.querySelectorAll("[data-comment-block]")].map((b) => b.getAttribute("data-comment-block"))).toEqual(["1", "2"]);
    expect(card()!.textContent).toContain("Second note.");
    vi.useFakeTimers();
    pointer(chip(), "pointerout");
    pointer(card()!, "pointerover"); // crossing the gap into the card keeps it
    await act(async () => { await vi.advanceTimersByTimeAsync(400); });
    expect(card()).not.toBeNull();
    pointer(card()!, "pointerout");
    await act(async () => { await vi.advanceTimersByTimeAsync(400); });
    expect(card()).toBeNull();
  });

  it("ignores a touch pointer's hover: a tap pins the card instead", async () => {
    vi.useFakeTimers();
    await render();
    pointer(chip(), "pointerover", "touch");
    await act(async () => { await vi.advanceTimersByTimeAsync(400); });
    expect(card()).toBeNull();
    vi.useRealTimers();
    act(() => chip().click());
    await vi.waitFor(() => expect(card()).not.toBeNull());
  });

  it("a click pins it until Escape, which gives the focus back to the chip; a press outside closes it too", async () => {
    await render();
    act(() => chip().click());
    await vi.waitFor(() => expect(card()).not.toBeNull());
    pointer(chip(), "pointerout");
    await new Promise((r) => setTimeout(r, 250));
    expect(card()).not.toBeNull(); // pinned: leaving does not close it
    act(() => void window.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true, cancelable: true })));
    expect(card()).toBeNull();
    expect(document.activeElement).toBe(chip());
    act(() => chip().click());
    await vi.waitFor(() => expect(card()).not.toBeNull());
    act(() => void card()!.dispatchEvent(new PointerEvent("pointerdown", { bubbles: true })));
    expect(card()).not.toBeNull(); // a press inside the card keeps it
    act(() => void document.body.dispatchEvent(new PointerEvent("pointerdown", { bubbles: true })));
    expect(card()).toBeNull();
    act(() => chip().click());
    await vi.waitFor(() => expect(card()).not.toBeNull());
    act(() => chip().click()); // the chip again closes it
    expect(card()).toBeNull();
  });
  it("from the keyboard the card takes the focus, and the focus leaving both closes it", async () => {
    await render();
    act(() => chip().click()); // detail 0: Enter or Space
    await vi.waitFor(() => expect(card()).not.toBeNull());
    await vi.waitFor(() => expect(card()!.contains(document.activeElement)).toBe(true));
    const elsewhere = document.body.appendChild(document.createElement("button"));
    act(() => elsewhere.focus());
    expect(card()).toBeNull();
    elsewhere.remove();
  });
});
