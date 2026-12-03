// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { t } from "../i18n";
import { QuotaRecheckButton } from "./QuotaRecheckButton";
let host: HTMLDivElement;
let root: Root;
beforeEach(() => { vi.useFakeTimers(); host = document.createElement("div"); document.body.append(host); root = createRoot(host); });
afterEach(() => { act(() => root.unmount()); host.remove(); vi.useRealTimers(); });
it("queries once, refreshes feedback and permits a new check after 30 seconds", async () => {
  const check = vi.fn(async () => {});
  act(() => root.render(<QuotaRecheckButton onCheck={check} />));
  const button = host.querySelector("button")!;
  await act(async () => { button.click(); button.click(); });
  expect(check).toHaveBeenCalledTimes(1);
  expect(button.disabled).toBe(true);
  expect(host.textContent).toContain(t("ui-modelpanel.quota_check_done"));
  act(() => vi.advanceTimersByTime(30_000));
  expect(button.disabled).toBe(false);
  await act(async () => button.click());
  expect(check).toHaveBeenCalledTimes(2);
});
it("reports a failed query without silently calling it successful", async () => {
  act(() => root.render(<QuotaRecheckButton onCheck={async () => { throw new Error("offline"); }} />));
  await act(async () => host.querySelector("button")!.click());
  expect(host.textContent).toContain(t("ui-modelpanel.quota_check_failed"));
});
