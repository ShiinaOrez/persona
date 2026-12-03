import { test as base, expect, type Locator, type Page, type WebSocketRoute } from "@playwright/test";
import type { FeedItem } from "../../src/lib/feed";
import { AT, MACHINE, MAIN_ID, MAIN_SESSION, PNG_1X1 } from "./fixtures/mock-hub";

interface TranscriptItem {
  id: string;
  seq: number;
  role: "user" | "assistant" | "system";
  kind: "text" | "thinking" | "tool_use" | "tool_result" | "fold";
  text?: string;
  ts: string;
  fold?: { items: number; tools: number; thoughts: number; through_seq: number; through_id?: string };
}

function buildConversationItems(turnsCount: number): TranscriptItem[] {
  const items: TranscriptItem[] = [];
  for (let i = 1; i <= turnsCount; i++) {
    const seqBase = (i - 1) * 4 + 1;
    const tId = `t${i}#0`;
    items.push({
      id: `u${i}#0`,
      seq: seqBase,
      role: "user",
      kind: "text",
      text: `Question ${i}: verify long conversation scroll anchor.`,
      ts: AT,
    });
    if (i % 5 === 0) {
      items.push({
        id: `fold-${i}`,
        seq: seqBase + 1,
        role: "assistant",
        kind: "fold",
        ts: AT,
        fold: { items: 1, tools: 1, thoughts: 0, through_seq: seqBase + 1, through_id: tId },
      });
    }
    items.push({
      id: `a${i}#0`,
      seq: seqBase + 2,
      role: "assistant",
      kind: "text",
      text:
        `Answer ${i}:\n\n` +
        Array(3)
          .fill("Detailed response block to ensure realistic multi-line transcript height and deferred segment behavior.")
          .join("\n\n"),
      ts: AT,
    });
  }
  return items;
}

interface HarnessController {
  page: Page;
  pushWs: (payload: Record<string, unknown>) => void;
  setServerState: (next: {
    history?: string;
    newestPageItems?: TranscriptItem[];
    toSeq?: number;
    committedToSeq?: number;
    totalTurns?: number;
    hasMoreOnNewest?: boolean;
  }) => void;
  beforeSeqRequests: number[];
}

type OpenLongChatFn = (opts?: {
  path?: string;
  language?: "en" | "zh-Hans" | "ja";
  reducedMotion?: "reduce" | "no-preference";
  totalTurns?: number;
  initialTailTurns?: number;
  theme?: "light" | "dark";
  viewport?: { width: number; height: number };
  loadOlder?: (items: TranscriptItem[]) => Promise<TranscriptItem[]>;
  feed?: Promise<FeedItem[]>;
}) => Promise<HarnessController>;

const test = base.extend<{ openLongChat: OpenLongChatFn }>({
  openLongChat: async ({ page }, use) => {
    const pageErrors: string[] = [];
    const consoleErrors: string[] = [];
    page.on("pageerror", (err) => pageErrors.push(String(err)));
    page.on("console", (msg) => {
      if (msg.type() === "error") consoleErrors.push(msg.text());
    });

    const openLongChat: OpenLongChatFn = async (opts = {}) => {
      const {
        path = `/persona/${MAIN_ID}`,
        language = "en",
        reducedMotion = "no-preference",
        totalTurns = 65,
        initialTailTurns = 55,
        theme = "light",
        viewport = { width: 1440, height: 900 },
        loadOlder,
        feed,
      } = opts;

      await page.setViewportSize(viewport);
      await page.emulateMedia({ colorScheme: theme, reducedMotion });

      await page.addInitScript(
        ({ langArg, themeArg }) => {
          localStorage.setItem("persona.token", "mock");
          localStorage.setItem("persona.language", langArg);
          localStorage.setItem("persona.theme", themeArg);
        },
        { langArg: language, themeArg: theme },
      );

      const allItems = buildConversationItems(totalTurns);
      const splitTurn = Math.max(0, totalTurns - initialTailTurns);
      const firstTailTurnStartIdx = allItems.findIndex((it) => it.id === `u${splitTurn + 1}#0`);
      const tailItemsInitial = firstTailTurnStartIdx >= 0 ? allItems.slice(firstTailTurnStartIdx) : allItems;
      const olderItems = firstTailTurnStartIdx > 0 ? allItems.slice(0, firstTailTurnStartIdx) : [];

      let history = "agy:h1";
      let newestPageItems = [...tailItemsInitial];
      let toSeq = allItems.at(-1)?.seq ?? 0;
      let committedToSeq: number | undefined;
      let totalInputs = totalTurns;
      let hasMoreOnNewest = olderItems.length > 0;
      const beforeSeqRequests: number[] = [];
      let wsConn: WebSocketRoute | undefined;

      const currentInputs = () =>
        Array.from({ length: totalInputs }, (_, idx) => ({
          id: `u${idx + 1}#0`,
          seq: idx * 4 + 1,
        }));

      await page.unrouteAll({ behavior: "ignoreErrors" });
      await page.route(/^https?:\/\/(?!127\.0\.0\.1|localhost|\[::1\])/, (route) => route.abort());
      await page.route("**/api/v1/**", async (route) => {
        const reqUrl = new URL(route.request().url());
        const apiPath = reqUrl.pathname.replace(/^.*\/api\/v1/, "");
        if (/\/file(?:\/|$)/.test(apiPath)) {
          return route.fulfill({ status: 200, contentType: "image/png", body: PNG_1X1 });
        }
        if (route.request().method() !== "GET") {
          return route.fulfill({ status: 200, contentType: "application/json", body: "{}" });
        }

        if (apiPath === `/sessions/${MACHINE.id}/${MAIN_ID}/items`) {
          if (reqUrl.searchParams.get("user_inputs") === "1") {
            return route.fulfill({
              status: 200,
              contentType: "application/json",
              body: JSON.stringify({
                total: totalInputs,
                history,
                inputs: currentInputs(),
              }),
            });
          }
          const beforeSeqRaw = reqUrl.searchParams.get("before_seq");
          if (beforeSeqRaw) {
            const beforeSeq = Number(beforeSeqRaw);
            beforeSeqRequests.push(beforeSeq);
            const batch = olderItems.filter((it) => it.seq < beforeSeq);
            return route.fulfill({
              status: 200,
              contentType: "application/json",
              body: JSON.stringify({
                items: loadOlder ? await loadOlder(batch) : batch,
                history,
                has_more: false,
              }),
            });
          }
          const afterSeqRaw = reqUrl.searchParams.get("after_seq");
          if (afterSeqRaw) {
            const afterSeq = Number(afterSeqRaw);
            const batch = newestPageItems.filter((it) => it.seq > afterSeq);
            return route.fulfill({
              status: 200,
              contentType: "application/json",
              body: JSON.stringify({
                items: batch,
                history,
                from_seq: afterSeq,
                to_seq: toSeq,
                ...(committedToSeq !== undefined ? { committed_to_seq: committedToSeq } : {}),
                more_after: false,
              }),
            });
          }
          return route.fulfill({
            status: 200,
            contentType: "application/json",
            body: JSON.stringify({
              items: newestPageItems,
              history,
              from_seq: hasMoreOnNewest ? (newestPageItems[0]?.seq ?? 1) - 1 : 0,
              to_seq: toSeq,
              ...(committedToSeq !== undefined ? { committed_to_seq: committedToSeq } : {}),
              has_more: hasMoreOnNewest,
            }),
          });
        }

        let data: unknown = {};
        if (apiPath === "/machines") data = { machines: [MACHINE] };
        else if (apiPath === "/sessions") data = { sessions: [MAIN_SESSION], total: 1, has_more: false };
        else if (apiPath === "/interactions") data = { interactions: [] };
        else if (apiPath === "/assistant") {
          data = { machine_id: MACHINE.id, main: MAIN_ID, conversations: [MAIN_SESSION], tasks: [], memory: [] };
        } else if (apiPath.endsWith("/feed")) {
          data = { items: feed ? await feed : [], plans: {}, task_cards: [] };
        } else if (apiPath === "/todos" || apiPath === "/extensions" || apiPath === "/managers") {
          data = { todos: [], extensions: [], managers: [] };
        } else if (
          apiPath === `/sessions/${MACHINE.id}/${MAIN_ID}` ||
          apiPath === `/sessions/${MACHINE.id}/${MAIN_ID}/info`
        ) {
          data = apiPath.endsWith("/info") ? MAIN_SESSION : { session: MAIN_SESSION };
        }

        return route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify(data) });
      });

      await page.routeWebSocket("**/api/v1/ws**", (ws) => {
        wsConn = ws;
        ws.send(JSON.stringify({ type: "hello", server_version: "demo", hub_name: "Demo hub", features: [] }));
        ws.send(JSON.stringify({ type: "machines", machines: [MACHINE] }));
        ws.send(JSON.stringify({ type: "sessions", machine_id: MACHINE.id, sessions: [MAIN_SESSION] }));
        ws.onMessage((msg) => {
          const text = String(msg);
          if (text.includes("app_ping")) ws.send(JSON.stringify({ type: "pong" }));
        });
      });

      await page.goto(path);
      await page.locator("[data-chat-scroll] section[data-segment]").first().waitFor({ state: "attached" });
      await page.evaluate(() => document.fonts.ready);

      return {
        page,
        beforeSeqRequests,
        pushWs: (payload) => wsConn?.send(JSON.stringify(payload)),
        setServerState: (next) => {
          if (next.history !== undefined) history = next.history;
          if (next.newestPageItems !== undefined) newestPageItems = next.newestPageItems;
          if (next.toSeq !== undefined) toSeq = next.toSeq;
          if ("committedToSeq" in next) committedToSeq = next.committedToSeq;
          if (next.totalTurns !== undefined) totalInputs = next.totalTurns;
          if (next.hasMoreOnNewest !== undefined) hasMoreOnNewest = next.hasMoreOnNewest;
        },
      };
    };

    await use(openLongChat);
    expect(pageErrors, "Unexpected pageerror during chat scroll test").toEqual([]);
    expect(consoleErrors, "Unexpected console.error during chat scroll test").toEqual([]);
  },
});

function holdResponse() {
  let release!: () => void;
  const ready = new Promise<void>((resolve) => { release = resolve; });
  return { ready, release };
}

const olderNotices: FeedItem[] = Array.from({ length: 42 }, (_, i) => ({
  id: `history-notice-${i}`,
  conversation: MAIN_ID,
  at: new Date(Date.parse(AT) - (42 - i) * 60_000).toISOString(),
  kind: "notice",
  body: { text: `Earlier activity ${i + 1}` },
}));

const recentNotice: FeedItem = {
  id: "recent-notice", conversation: MAIN_ID, at: AT, kind: "notice",
  body: { text: "Recent activity already loaded" },
};

function bottomGap(scroller: Locator) {
  return scroller.evaluate((el) => el.scrollHeight - el.clientHeight - el.scrollTop);
}

function messageOffset(scroller: Locator, id: string) {
  return scroller.locator(`[data-line="seg:${id}"] > section`).evaluate((el) =>
    el.getBoundingClientRect().top - el.closest("[data-chat-scroll]")!.getBoundingClientRect().top,
  );
}

async function scrollToReadingPosition(scroller: Locator, top: number) {
  await scroller.evaluate((el, top) => {
    el.dispatchEvent(new WheelEvent("wheel", { deltaY: top - el.scrollTop, bubbles: true }));
    el.scrollTop = top;
    el.dispatchEvent(new Event("scroll"));
  }, top);
}

test.describe("main chat history scroll anchor", () => {
  for (const withNewMessage of [false, true]) {
    test(`keeps the latest reading position when an empty history page reveals activity (new message: ${withNewMessage})`, async ({
      page, openLongChat,
    }) => {
      const older = holdResponse();
      const ctrl = await openLongChat({
        totalTurns: 7, initialTailTurns: 5, feed: Promise.resolve([...olderNotices, recentNotice]),
        loadOlder: async () => { await older.ready; return []; },
      });
      const scroller = page.locator("[data-chat-scroll]");
      await expect(scroller.getByText("Recent activity already loaded")).toBeAttached();
      await expect.poll(() => bottomGap(scroller)).toBeLessThanOrEqual(1);
      await scrollToReadingPosition(scroller, 180);
      await expect(scroller.locator("[data-loading-earlier]")).toBeVisible();

      if (withNewMessage) {
        ctrl.pushWs({
          type: "items", machine_id: MACHINE.id, session_id: MAIN_ID,
          history: "agy:h1", from_seq: 27, to_seq: 28,
          items: [{ id: "live#0", seq: 28, role: "user", kind: "text", ts: AT, text: "New live message" }],
        });
        await expect(scroller.getByText("New live message", { exact: true })).toBeAttached();
        // The browser can update scrollTop before React gets the scroll event.
        await scroller.evaluate((el) => {
          el.addEventListener("scroll", (event) => event.stopImmediatePropagation(), { capture: true });
          el.scrollTop = 40;
        });
      } else {
        await scrollToReadingPosition(scroller, 40);
      }
      const offset = await messageOffset(scroller, "u3#0");
      await expect(scroller.getByText("Question 3:", { exact: false })).toBeInViewport();
      older.release();
      await expect(scroller.getByTestId("feed-notice")).toHaveCount(olderNotices.length + 1);
      await expect(scroller.locator("[data-loading-earlier]")).toHaveCount(0);
      expect(ctrl.beforeSeqRequests).toContain(9);
      expect(Math.abs(await messageOffset(scroller, "u3#0") - offset)).toBeLessThan(1);
    });
  }

  test("keeps the visible message when older activity arrives after a populated history page", async ({ page, openLongChat }) => {
    const older = holdResponse();
    const feed = holdResponse();
    await openLongChat({
      totalTurns: 7, initialTailTurns: 5, feed: feed.ready.then(() => olderNotices),
      loadOlder: async (items) => { await older.ready; return items; },
    });
    const scroller = page.locator("[data-chat-scroll]");
    await expect.poll(() => bottomGap(scroller)).toBeLessThanOrEqual(1);
    await scrollToReadingPosition(scroller, 40);
    await expect(scroller.locator("[data-loading-earlier]")).toBeVisible();
    const offsetBeforePage = await messageOffset(scroller, "u3#0");
    older.release();
    await expect(scroller.getByText("Question 1:", { exact: false })).toBeAttached();
    await expect.poll(async () => Math.abs(await messageOffset(scroller, "u3#0") - offsetBeforePage)).toBeLessThan(1);

    // A reader can move again before the separate activity response comes back.
    const top = await scroller.evaluate((el) => el.scrollTop);
    await scrollToReadingPosition(scroller, top + 50);
    const offset = await messageOffset(scroller, "u3#0");
    feed.release();
    await expect(scroller.getByTestId("feed-notice")).toHaveCount(olderNotices.length);
    expect(Math.abs(await messageOffset(scroller, "u3#0") - offset)).toBeLessThan(1);
  });

  for (const scrolling of [false, true]) {
    test(`keeps the visible message when deferred history cards render (scrolling: ${scrolling})`, async ({ page, openLongChat }) => {
      const older = holdResponse();
      const cardModule = holdResponse();
      const calls: FeedItem[] = olderNotices.slice(0, 24).map(({ id, at, conversation }) => ({
        id, at, conversation, kind: "urgent_call",
        body: { id, title: `Earlier call ${id}`, state: "ended" },
      }));
      await openLongChat({
        totalTurns: 7, initialTailTurns: 5, feed: Promise.resolve([...calls, recentNotice]),
        loadOlder: async () => { await older.ready; return []; },
      });
      const cardChunk = /\/assets\/UrgentCallLine-[^/]+\.js$/;
      await page.route(cardChunk, async (route) => {
        await cardModule.ready;
        await route.continue();
      });
      const scroller = page.locator("[data-chat-scroll]");
      await expect(scroller.getByText("Recent activity already loaded")).toBeAttached();
      await expect.poll(() => bottomGap(scroller)).toBeLessThanOrEqual(1);
      await scrollToReadingPosition(scroller, 40);
      await expect(scroller.locator("[data-loading-earlier]")).toBeVisible();
      const offset = await messageOffset(scroller, "u3#0");
      const requested = page.waitForRequest((request) => cardChunk.test(request.url()));
      older.release();
      await requested;
      const cards = scroller.getByRole("button", { name: /Earlier call/ });
      await expect(cards).toHaveCount(0);
      if (scrolling) {
        await scroller.evaluate((el) => {
          const content = el.querySelector("[data-chat-content]")!;
          const observer = new MutationObserver(() => {
            if (!content.textContent?.includes("Earlier call ")) return;
            observer.disconnect();
            // Deliver the scroll event after the cards mount and before resize observers run.
            el.scrollTop += 10;
            el.dispatchEvent(new Event("scroll"));
          });
          observer.observe(content, { childList: true, subtree: true });
        });
      }
      cardModule.release();
      await expect(cards).toHaveCount(calls.length);
      await expect.poll(async () => Math.abs(await messageOffset(scroller, "u3#0") - offset + (scrolling ? 10 : 0))).toBeLessThan(1);
    });
  }

  test("keeps a paragraph in place when its partially visible reply grows above it", async ({ page, openLongChat }) => {
    await openLongChat({ totalTurns: 5, initialTailTurns: 5 });
    const scroller = page.locator("[data-chat-scroll]");
    await expect.poll(() => bottomGap(scroller)).toBeLessThanOrEqual(1);
    await scrollToReadingPosition(scroller, 180);
    const turn = scroller.locator('[data-line="seg:u1#0"] > section');
    const paragraph = turn.getByText(/^Detailed response block/).last();
    await expect(paragraph).toBeInViewport();
    const offset = () => paragraph.evaluate((el) =>
      el.getBoundingClientRect().top - el.closest("[data-chat-scroll]")!.getBoundingClientRect().top,
    );
    const before = await offset();
    await turn.evaluate((section) => {
      // Model a delayed attachment adding height above the visible paragraph within the existing exchange.
      const attachment = document.createElement("div");
      attachment.style.flex = "0 0 160px";
      section.prepend(attachment);
    });
    await expect.poll(async () => Math.abs(await offset() - before)).toBeLessThan(1);
  });

  test("fills a short first page while keeping the latest messages in view", async ({ page, openLongChat }) => {
    const older = holdResponse();
    const ctrl = await openLongChat({
      totalTurns: 3, initialTailTurns: 1,
      loadOlder: async (items) => { await older.ready; return items; },
    });
    const scroller = page.locator("[data-chat-scroll]");
    await expect(scroller.locator("[data-loading-earlier]")).toBeVisible();
    expect(await scroller.evaluate((el) => el.scrollHeight - el.clientHeight)).toBe(0);
    older.release();
    await expect(scroller.getByText("Question 1:", { exact: false })).toBeAttached();
    await expect.poll(() => bottomGap(scroller)).toBeLessThanOrEqual(1);
    await expect(scroller.getByText("Answer 3:", { exact: false })).toBeInViewport();
    expect(ctrl.beforeSeqRequests).toEqual([9]);
  });
});

test.describe("chat-scroll-stability real Chromium regression suite", () => {
  for (const motion of ["no-preference", "reduce"] as const) {
    test(`stays pinned on idle stream bursts, margin clicks, and blur; jumps to bottom monotonically under active streaming (reducedMotion=${motion})`, async ({
      openLongChat,
    }) => {
      const ctrl = await openLongChat({ reducedMotion: motion });
      const { page } = ctrl;
      const scroller = page.locator("[data-chat-scroll]");

      // Verify deferred long-chat windowing is active (> 40 segments).
      await page.waitForFunction(() => document.querySelectorAll("[data-chat-scroll] section[data-segment]").length >= 45);
      await expect(page.locator("[data-segment-placeholder]").first()).toBeAttached();

      // 1. Click wide empty dark centering margin (outside NavRail gutter & content column) + blur + rapid streaming bursts.
      const box = await scroller.boundingBox();
      expect(box).not.toBeNull();
      await page.mouse.click(box!.x + 80, box!.y + 200);
      await page.evaluate(() => window.dispatchEvent(new Event("blur")));

      const liveUserSeq = 261;
      ctrl.pushWs({
        type: "items",
        machine_id: MACHINE.id,
        session_id: MAIN_ID,
        history: "agy:h1",
        from_seq: 260,
        to_seq: liveUserSeq,
        items: [{ id: "u66#0", seq: liveUserSeq, role: "user", kind: "text", text: "Active turn", ts: AT }],
      });
      for (let k = 1; k <= 5; k++) {
        ctrl.pushWs({
          type: "delta",
          machine_id: MACHINE.id,
          session_id: MAIN_ID,
          text: `Streaming paragraph ${k}\n` + "word ".repeat(k * 8),
        });
        await page.waitForTimeout(40);
      }

      await expect(page.locator("[data-jump-pill]")).toHaveCount(0);
      const bottomGap = await scroller.evaluate((el) => Math.abs(el.scrollHeight - el.scrollTop - el.clientHeight));
      expect(bottomGap).toBeLessThanOrEqual(4);

      // 2. Scroll to top (< 250px) so earlier turns load, then verify jump pill is visible near top.
      await scroller.hover();
      await scroller.evaluate((el) => {
        el.dispatchEvent(new WheelEvent("wheel", { deltaY: -120, bubbles: true }));
        el.scrollTop = 120;
      });
      await page.waitForFunction(() => document.body.textContent?.includes("Question 1:"));
      ctrl.beforeSeqRequests.length = 0;

      await scroller.evaluate((el) => {
        el.dispatchEvent(new WheelEvent("wheel", { deltaY: -120, bubbles: true }));
        el.scrollTop = 90;
      });
      // Let deferred older turns near the top finish mounting/measuring before probing the jump itself.
      await page.waitForTimeout(250);
      ctrl.beforeSeqRequests.length = 0;
      const pill = page.locator("[data-jump-pill]");
      await expect(pill).toBeVisible();

      // Install per-frame rAF probe BEFORE clicking Jump Pill, while streaming chunks every 45ms.
      await scroller.evaluate((el) => {
        const w = window as unknown as {
          __jumpProbe?: { tops: number[]; reversals: number; done: boolean };
        };
        const state = { tops: [el.scrollTop], reversals: 0, done: false };
        w.__jumpProbe = state;
        let idle = 0;
        const tick = () => {
          const cur = el.scrollTop;
          const prev = state.tops[state.tops.length - 1]!;
          if (cur < prev - 2) state.reversals++;
          state.tops.push(cur);
          const gap = Math.abs(el.scrollHeight - cur - el.clientHeight);
          if (gap <= 3 && !document.querySelector("[data-jump-pill]")) idle++;
          else idle = 0;
          if (idle >= 5 || state.tops.length >= 300) {
            state.done = true;
            return;
          }
          requestAnimationFrame(tick);
        };
        requestAnimationFrame(tick);
      });

      const streamTimer = setInterval(() => {
        ctrl.pushWs({
          type: "delta",
          machine_id: MACHINE.id,
          session_id: MAIN_ID,
          text: `Live update at ${Date.now()}\n` + "token ".repeat(24),
        });
      }, 45);
      try {
        await pill.click();
        await page.waitForFunction(
          () => (window as unknown as { __jumpProbe?: { done: boolean } }).__jumpProbe?.done === true,
          { timeout: 10_000 },
        );
      } finally {
        clearInterval(streamTimer);
      }

      const probe = await page.evaluate(
        () => (window as unknown as { __jumpProbe: { tops: number[]; reversals: number } }).__jumpProbe,
      );
      expect(probe.reversals, `Expected monotonic jump without backward oscillation; tops=${probe.tops.slice(0, 15)}`).toBe(0);
      expect(ctrl.beforeSeqRequests, "Jumping to end from top must not fire loadEarlier requests").toEqual([]);
      await expect(pill).toHaveCount(0);
      const finalGap = await scroller.evaluate((el) => Math.abs(el.scrollHeight - el.scrollTop - el.clientHeight));
      expect(finalGap).toBeLessThanOrEqual(4);
    });
  }

  test("preserves loaded older turns, reading viewport anchor, and NavRail on projected tail graduation", async ({
    openLongChat,
  }) => {
    const allItems = buildConversationItems(65);
    const ctrl = await openLongChat({ reducedMotion: "no-preference", totalTurns: 65, initialTailTurns: 55 });
    const { page } = ctrl;
    const scroller = page.locator("[data-chat-scroll]");
    const rail = page.locator("[data-nav-rail]");
    await expect(rail).toBeVisible();
    const initialTicks = await rail.locator("button[data-tick]").count();
    expect(initialTicks).toBeGreaterThanOrEqual(10);

    // Load older pages and anchor on Question 15 in the viewport.
    await scroller.evaluate((el) => {
      el.dispatchEvent(new WheelEvent("wheel", { deltaY: -120, bubbles: true }));
      el.scrollTop = 100;
    });
    await page.waitForFunction(() => document.body.textContent?.includes("Question 1:"));

    await scroller.evaluate(() => {
      const target = [...document.querySelectorAll<HTMLElement>("[data-user-bubble]")].find((el) =>
        el.textContent?.includes("Question 15:"),
      );
      target?.scrollIntoView({ block: "start" });
      const sc = document.querySelector<HTMLElement>("[data-chat-scroll]");
      sc?.dispatchEvent(new Event("scroll"));
    });
    await page.waitForTimeout(250);

    const anchorBefore = await page.evaluate(() => {
      const sc = document.querySelector<HTMLElement>("[data-chat-scroll]")!;
      const el = [...document.querySelectorAll<HTMLElement>("[data-user-bubble]")].find((x) =>
        x.textContent?.includes("Question 15:"),
      )!;
      return el.getBoundingClientRect().top - sc.getBoundingClientRect().top;
    });

    // Live turn 66 streams synthetic seqs 261..265 under agy:h1.
    const prevCommitted = allItems.at(-1)!.seq;
    ctrl.pushWs({
      type: "items",
      machine_id: MACHINE.id,
      session_id: MAIN_ID,
      history: "agy:h1",
      from_seq: prevCommitted,
      to_seq: 265,
      items: [
        { id: "u66#0", seq: 261, role: "user", kind: "text", text: "Background turn", ts: AT },
        { id: "syn#1", seq: 263, role: "assistant", kind: "text", text: "Synthetic thinking", ts: AT },
        { id: "a66#0", seq: 265, role: "assistant", kind: "text", text: "Synthetic answer", ts: AT },
      ],
    });
    await page.waitForTimeout(150);

    // Export graduates turn 66 -> agy:h2 with only newest 2 turns in HTTP response and shrunk tail seq (265 -> 263).
    const graduatedTail: TranscriptItem[] = [
      ...allItems.slice(-3),
      { id: "u66#0", seq: 261, role: "user", kind: "text", text: "Background turn", ts: AT },
      { id: "a66#0", seq: 263, role: "assistant", kind: "text", text: "Exported final background answer", ts: AT },
    ];
    ctrl.setServerState({
      history: "agy:h2",
      newestPageItems: graduatedTail,
      toSeq: 263,
      committedToSeq: undefined,
      totalTurns: 66,
      hasMoreOnNewest: true,
    });
    ctrl.pushWs({
      type: "items",
      machine_id: MACHINE.id,
      session_id: MAIN_ID,
      history: "agy:h2",
      from_seq: 0,
      to_seq: 263,
      items: [],
    });

    await page.waitForFunction(() => document.body.textContent?.includes("Exported final background answer"));
    await page.waitForTimeout(150);

    const afterState = await page.evaluate(() => {
      const sc = document.querySelector<HTMLElement>("[data-chat-scroll]")!;
      const hasQ1 = [...document.querySelectorAll("[data-chat-scroll] section[data-segment]")].some((x) =>
        x.textContent?.includes("Question 1:"),
      );
      const q15 = [...document.querySelectorAll<HTMLElement>("[data-user-bubble]")].find((x) =>
        x.textContent?.includes("Question 15:"),
      );
      const anchorTop = q15 ? q15.getBoundingClientRect().top - sc.getBoundingClientRect().top : NaN;
      const railTicks = document.querySelectorAll("[data-nav-rail] button[data-tick]").length;
      return { hasQ1, anchorTop, railTicks };
    });

    expect(afterState.hasQ1).toBe(true);
    expect(Math.abs(afterState.anchorTop - anchorBefore)).toBeLessThanOrEqual(2);
    expect(afterState.railTicks).toBeGreaterThanOrEqual(initialTicks);
  });

  test("consumes one-shot ?at= deep link so reloading after returning to bottom stays at latest messages", async ({
    openLongChat,
  }) => {
    const ctrl = await openLongChat({
      path: `/persona/${MAIN_ID}?at=${encodeURIComponent("u46#0")}`,
      reducedMotion: "reduce",
      totalTurns: 65,
      initialTailTurns: 20,
    });
    const { page } = ctrl;

    // Wait for landing and verify `?at=` was cleaned from address bar.
    await page.waitForFunction(() => !new URL(window.location.href).searchParams.has("at"));
    expect(new URL(page.url()).searchParams.has("at")).toBe(false);

    const pill = page.locator("[data-jump-pill]");
    await expect(pill).toBeVisible();
    await pill.click();
    await expect(pill).toHaveCount(0);

    await page.reload();
    await page.locator("[data-chat-scroll] section[data-segment]").first().waitFor({ state: "attached" });
    await page.waitForTimeout(150);

    expect(new URL(page.url()).searchParams.has("at")).toBe(false);
    await expect(pill).toHaveCount(0);
    const gap = await page.locator("[data-chat-scroll]").evaluate((el) =>
      Math.abs(el.scrollHeight - el.scrollTop - el.clientHeight),
    );
    expect(gap).toBeLessThanOrEqual(4);
  });

  for (const lang of ["en", "zh-Hans", "ja"] as const) {
    test(`renders localized jump pill and returns cleanly to bottom (${lang})`, async ({ openLongChat }) => {
      const { page } = await openLongChat({
        language: lang,
        reducedMotion: "no-preference",
        totalTurns: 20,
        initialTailTurns: 20,
      });
      const scroller = page.locator("[data-chat-scroll]");
      await scroller.evaluate((el) => {
        el.dispatchEvent(new WheelEvent("wheel", { deltaY: -120, bubbles: true }));
        el.scrollTop = 200;
      });
      const pill = page.locator("[data-jump-pill]");
      await expect(pill).toBeVisible();
      await pill.click();
      await expect(pill).toHaveCount(0);
      await expect
        .poll(() => scroller.evaluate((el) => Math.abs(el.scrollHeight - el.scrollTop - el.clientHeight)), { timeout: 5_000 })
        .toBeLessThanOrEqual(4);
    });
  }
});
