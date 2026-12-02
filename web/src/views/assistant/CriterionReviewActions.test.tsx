// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { Todo } from "../../lib/todos";
import { CriterionReviewActions } from "./CriterionReviewActions";
import { CriterionSummary } from "./CriterionSummary";
import { ApiError } from "../../lib/api";
const mocks = vi.hoisted(() => ({ send: vi.fn(), put: vi.fn(), refresh: vi.fn(), supported: true }));
vi.mock("../../lib/ops", () => ({ apiOp: mocks.send }));
vi.mock("../../lib/store", async () => {
 const actual = await vi.importActual<typeof import("../../lib/store")>("../../lib/store");
 return { ...actual, putTodo: mocks.put, refreshTodos: mocks.refresh,
 useStore: <T,>(selector: (state: ReturnType<typeof actual.getState>) => T) => selector({ ...actual.getState(), features: mocks.supported ? ["todo_criterion_review"] : [] }) };
});
const todo: Todo = { id: "demo", title: "Preview export", created_at: "", updated_at: "", supervision: { supervisor: "main", done_when: ["HTML preview works", "Screenshot attached"], criteria: [
 { criterion: "HTML preview works", state: "met", evidence: "Checked", review: { revision: "revision-1", actions: ["pass", "return"] } },
 { criterion: "Screenshot attached", state: "pending", review: { revision: "image-1", actions: ["pass", "return"] } },
] } };
let root: Root, host: HTMLDivElement;
async function click(text: string) {
 const button = [...document.querySelectorAll("button")].filter((b) => b.textContent === text).at(-1);
 expect(button).toBeTruthy();
 await act(async () => button!.click());
}
async function reason() {
 const textarea = document.querySelector("textarea")!;
 await act(async () => {
  Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!.call(textarea, "Please fix the screenshot");
  textarea.dispatchEvent(new Event("input", { bubbles: true }));
 });
}
beforeEach(() => {
 mocks.supported = true; mocks.send.mockReset(); mocks.put.mockReset(); mocks.refresh.mockReset();
 host = document.createElement("div"); document.body.append(host); root = createRoot(host);
 mocks.send.mockResolvedValue({ todo, delivery: "sent" });
});
afterEach(async () => { await act(async () => root.unmount()); host.remove(); });
describe("card return scope", () => {
 it("keeps criteria read-only and offers only one return control outside them", async () => {
  await act(async () => root.render(<><CriterionSummary todo={todo} /><CriterionReviewActions todo={todo} /></>));
  expect(host.querySelector('[data-criterion-summary]')!.querySelectorAll("button, select")).toHaveLength(0);
  expect(host.querySelectorAll("button")).toHaveLength(1);
  expect(host.textContent).not.toContain("通过此条");
 });
 it("returns only the selected criterion using its captured revision", async () => {
  await act(async () => root.render(<CriterionReviewActions todo={todo} />));
  await click("打回");
  const select = document.querySelector("select")!;
  await act(async () => { select.value = "Screenshot attached"; select.dispatchEvent(new Event("change", { bubbles: true })); });
  await reason();
  const updated = { ...todo, supervision: { ...todo.supervision!, criteria: todo.supervision!.criteria!.map((c) => ({ ...c, review: { ...c.review!, revision: "new-revision" } })) } };
  await act(async () => root.render(<CriterionReviewActions todo={updated} />));
  await click("打回");
  expect(mocks.send).toHaveBeenCalledTimes(1);
  expect(JSON.parse(mocks.send.mock.calls[0][1].body)).toEqual({ criterion: "Screenshot attached", revision: "image-1", action: "return", reason: "Please fix the screenshot" });
  expect(mocks.put).toHaveBeenCalledWith({ ...todo, manager: undefined });
 });
 it("retains the reason and requires a fresh scope after a revision conflict", async () => {
  mocks.send.mockRejectedValue(new ApiError(409, "changed", {}));
  await act(async () => root.render(<CriterionReviewActions todo={todo} />));
  await click("打回"); await reason(); await click("打回");
  expect(mocks.refresh).toHaveBeenCalledTimes(1);
  expect(document.querySelector("textarea")!.value).toBe("Please fix the screenshot");
  expect([...document.querySelectorAll("button")].filter((b) => b.textContent === "打回").at(-1)!.disabled).toBe(true);
 });
 it("does not submit a scope captured for another manager", async () => {
  await act(async () => root.render(<CriterionReviewActions todo={todo} />));
  await click("打回"); await reason();
  await act(async () => root.render(<CriterionReviewActions todo={{ ...todo, manager: "another-owner" }} />));
  await click("打回");
  expect(mocks.send).not.toHaveBeenCalled();
 });
 it("offers no return control without a server return affordance", async () => {
  const legacy = { ...todo, supervision: { ...todo.supervision!, criteria: todo.supervision!.criteria!.map((c) => ({ ...c, review: undefined })) } };
  await act(async () => root.render(<CriterionReviewActions todo={legacy} />));
  expect(host.querySelectorAll("button")).toHaveLength(0);
 });
 it("honors the shared admission guard and server capability", async () => {
  await act(async () => root.render(<CriterionReviewActions todo={todo} admission={{ current: true }} />));
  await click("打回"); expect(document.querySelector("select")).toBeNull();
  mocks.supported = false;
  await act(async () => root.render(<CriterionReviewActions todo={todo} />));
  expect(host.querySelectorAll("button")).toHaveLength(0);
 });
});
