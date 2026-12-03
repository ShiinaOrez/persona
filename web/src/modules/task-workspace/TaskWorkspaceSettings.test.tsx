// @vitest-environment jsdom
// Task Workspace lazy Settings page (#19908 P4-8): verifies all 3+1 panels
// (Workspace preference & naming, Direction notes with notes_at concurrency,
// Repositories CRUD transport, Attention preferences with /attention-prefs),
// Manager scoping without cross-manager bleed, and 404/503 recovery UI.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

vi.hoisted(() => {
  globalThis.ResizeObserver ??= class {
    observe() {}
    unobserve() {}
    disconnect() {}
  } as unknown as typeof ResizeObserver;
  window.matchMedia ??= ((query: string) => ({
    matches: false,
    media: query,
    onchange: null,
    addEventListener() {},
    removeEventListener() {},
    addListener() {},
    removeListener() {},
    dispatchEvent: () => false,
  })) as typeof window.matchMedia;
});

import { initI18n, t } from "../../i18n";
import { resetTodosV2StateForTest } from "../../lib/labs-todos-v2";
import { chooseManager, MANAGER_HEADER, resetManagerChoice, setRosterDefault } from "../../lib/manager-choice";
import { getState, reset as resetStore } from "../../lib/store";
import { WORKSPACE_NAMING_VERSION } from "../../lib/workspace-naming";
import { clearWorkspaceCache } from "./api";
import { TaskWorkspaceSettings } from "./TaskWorkspaceSettings";
import enTaskWorkspace from "./locales/en/task-workspace.json";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

function json(body: unknown, status = 200) {
  return Promise.resolve(
    new Response(JSON.stringify(body), {
      status,
      headers: { "Content-Type": "application/json" },
    }),
  );
}

const flush = async () => {
  for (let i = 0; i < 10; i++) {
    await act(async () => {
      await Promise.resolve();
    });
  }
};

function setControlValue(el: HTMLInputElement | HTMLTextAreaElement | HTMLSelectElement, value: string) {
  const proto = el instanceof HTMLTextAreaElement
    ? HTMLTextAreaElement.prototype
    : el instanceof HTMLSelectElement
      ? HTMLSelectElement.prototype
      : HTMLInputElement.prototype;
  Object.getOwnPropertyDescriptor(proto, "value")!.set!.call(el, value);
  el.dispatchEvent(new Event(el instanceof HTMLSelectElement ? "change" : "input", { bubbles: true }));
}

let host: HTMLDivElement;
let root: Root;

beforeEach(async () => {
  await initI18n("en", {
    en: async () => ({
      default: Object.fromEntries(Object.entries(enTaskWorkspace).map(([k, v]) => [`task-workspace.${k}`, v])),
      fallbacks: {},
    }),
  });
  localStorage.clear();
  resetStore();
  resetTodosV2StateForTest();
  resetManagerChoice();
  setRosterDefault("assistant");
  clearWorkspaceCache();
  Object.assign(getState(), {
    loaded: true,
    machines: [{ id: "m-dev", name: "Dev Mac", online: true }],
    assistant: { manager: "assistant", todos_v2: true, tasks_kernel: true },
  });
  history.replaceState(null, "", "/settings?tab=task-workspace");
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  resetStore();
  resetTodosV2StateForTest();
  resetManagerChoice();
  clearWorkspaceCache();
  localStorage.clear();
  vi.unstubAllGlobals();
});

describe("TaskWorkspaceSettings (P4-8)", () => {
  it("loads and updates all 3+1 panels against /api/v1/modules/task-workspace/*", async () => {
    const calls: { method: string; path: string; manager: string | null; body?: unknown }[] = [];
    let preference: "prefer-existing" | "prefer-new" = "prefer-existing";
    let baseDir = "~/work";
    let notes = "Ship clean slices";
    let notesAt = "2026-12-01T10:00:00Z";
    let digestMinutes = 30;
    let repos = [
      {
        id: "repo_1",
        provider: "github",
        instance_url: "https://github.com",
        path: "nwverse/persona",
        canonical_url: "https://github.com/nwverse/persona",
        name: "Persona",
        verification_status: "verified",
        verified_at: "2026-12-01T09:00:00Z",
      },
    ];

    vi.stubGlobal("fetch", vi.fn((input: RequestInfo | URL, init?: RequestInit) => {
      const url = new URL(String(input), "http://hub.example.com");
      const method = init?.method ?? "GET";
      const manager = new Headers(init?.headers).get(MANAGER_HEADER);
      const body = init?.body ? JSON.parse(String(init.body)) : undefined;
      calls.push({ method, path: url.pathname, manager, body });

      if (url.pathname === "/api/v1/modules/task-workspace/workspace-profiles") {
        if (method === "PUT") {
          if (body.task_workspace_preference) preference = body.task_workspace_preference;
          if (body.workspace_rules && "base_directory" in body.workspace_rules) {
            baseDir = body.workspace_rules.base_directory ?? "";
          }
        }
        return json({
          manager: manager ?? "assistant",
          workspace_naming_version: WORKSPACE_NAMING_VERSION,
          workspace_rules: baseDir ? { base_directory: baseDir } : {},
          effective_workspace_rules: { base_directory: baseDir || "~/workspace" },
          system_defaults: {
            base_directory: "~/workspace",
            task_directory_template: "task-{id}",
            branch_template: "persona/{id}",
          },
          task_workspace_preference: preference,
        });
      }
      if (url.pathname === "/api/v1/modules/task-workspace/directions") {
        return json({
          manager: manager ?? "assistant",
          directions: [
            { id: "dir_1", name: "Tasks Architecture", project: "Persona", notes, notes_at: notesAt },
            { id: "dir_ended", name: "Archived Dir", ended_at: "2026-11-01T00:00:00Z" },
          ],
        });
      }
      if (url.pathname === "/api/v1/modules/task-workspace/directions/dir_1/notes" && method === "PUT") {
        expect(body.notes_at).toBe(notesAt);
        notes = body.notes;
        notesAt = "2026-12-02T12:00:00Z";
        return json({ notes, notes_at: notesAt });
      }
      if (url.pathname === "/api/v1/modules/task-workspace/repositories" && method === "GET") {
        return json({ manager: manager ?? "assistant", catalog_revision: 3, repositories: repos });
      }
      if (url.pathname === "/api/v1/modules/task-workspace/repositories/providers") {
        return json({
          manager: manager ?? "assistant",
          providers: [{ id: "github", name: "GitHub", builtin: true, hosts: ["github.com"], state: "available" }],
        });
      }
      if (url.pathname === "/api/v1/modules/task-workspace/repositories/repo_1" && method === "DELETE") {
        repos = [];
        return json({ receipt: "rcpt_1" });
      }
      if (url.pathname === "/api/v1/modules/task-workspace/attention-prefs") {
        if (method === "PUT") digestMinutes = body.digest_window_minutes;
        return json({ manager: manager ?? "assistant", digest_window_minutes: digestMinutes });
      }
      if (url.pathname === "/api/v1/assistant") {
        if (method === "PUT") {
          return json({
            manager: manager ?? "assistant",
            todos_v2: true,
            todos_v2_auto_seen: body.todos_v2_auto_seen ?? "all_autonomous",
            todos_v2_digest_window_minutes: digestMinutes,
          });
        }
        return json({
          manager: manager ?? "assistant",
          machine_id: "m-dev",
          todos_v2: true,
          todos_v2_auto_seen: "all_autonomous",
          todos_v2_pending_review_sla_hours: 24,
          todos_v2_can_wait_sla_hours: 48,
          todos_v2_quiet_hours: "",
          todos_v2_digest_window_minutes: digestMinutes,
          todos_v2_fold_children: true,
        });
      }
      return json({});
    }));

    // Auto-expand repositories when arriving via #repositories anchor
    history.replaceState(null, "", "/settings?tab=task-workspace#repositories");

    act(() => root.render(<TaskWorkspaceSettings tab="task-workspace" />));
    await flush();

    // 1. Workspace preference write goes to /workspace-profiles
    const prefSelect = host.querySelector<HTMLSelectElement>(
      `select[aria-label="${t("settings-assistantsettings.workspace_preference")}"]`,
    )!;
    expect(prefSelect.value).toBe("prefer-existing");
    await act(async () => setControlValue(prefSelect, "prefer-new"));
    await flush();
    expect(prefSelect.value).toBe("prefer-new");
    expect(calls).toContainEqual(expect.objectContaining({
      method: "PUT",
      path: "/api/v1/modules/task-workspace/workspace-profiles",
      manager: "assistant",
      body: { task_workspace_preference: "prefer-new" },
    }));

    // 1b. Workspace naming rules editor opens and saves via /workspace-profiles
    const namingToggle = host.querySelector<HTMLButtonElement>(".workspace-naming-toggle")!;
    act(() => namingToggle.click());
    await flush();
    const baseDirInput = host.querySelector<HTMLInputElement>('input[value="~/work"]')!;
    act(() => setControlValue(baseDirInput, "~/projects"));
    await flush();
    const saveNamingBtn = [...host.querySelectorAll<HTMLButtonElement>("[data-workspace-naming] button")]
      .find((b) => b.textContent === t("common.save"))!;
    act(() => saveNamingBtn.click());
    await flush();
    expect(calls).toContainEqual(expect.objectContaining({
      method: "PUT",
      path: "/api/v1/modules/task-workspace/workspace-profiles",
      body: {
        workspace_rules: {
          base_directory: "~/projects",
          task_directory_template: null,
          branch_template: null,
        },
      },
    }));

    // 2. Directions list filters out ended directions and sends notes_at on save
    expect(host.querySelector('[data-direction="dir_1"]')).not.toBeNull();
    expect(host.querySelector('[data-direction="dir_ended"]')).toBeNull();
    const notesArea = host.querySelector<HTMLTextAreaElement>('[data-direction="dir_1"] textarea')!;
    act(() => setControlValue(notesArea, "Updated direction guidance"));
    await flush();
    const saveNotesBtn = [...host.querySelectorAll<HTMLButtonElement>('[data-direction="dir_1"] button')]
      .find((b) => b.textContent === t("common.save"))!;
    act(() => saveNotesBtn.click());
    await flush();
    expect(calls).toContainEqual(expect.objectContaining({
      method: "PUT",
      path: "/api/v1/modules/task-workspace/directions/dir_1/notes",
      body: { notes: "Updated direction guidance", notes_at: "2026-12-01T10:00:00Z" },
    }));

    // 3. Repositories auto-expanded via #repositories and uses module transport
    expect(host.querySelector('[data-settings-group="repositories"]')).not.toBeNull();
    expect(host.querySelector('[data-repository="repo_1"]')).not.toBeNull();
    expect(calls).toContainEqual(expect.objectContaining({
      method: "GET",
      path: "/api/v1/modules/task-workspace/repositories",
      manager: "assistant",
    }));

    // 4. Attention preferences: digest window routes to /attention-prefs; other prefs use /assistant
    const digestGroup = host.querySelector<HTMLElement>('[data-todos-v2-pref="todos_v2_digest_window_minutes"]')!;
    const digest60Btn = [...digestGroup.querySelectorAll<HTMLButtonElement>("button")]
      .find((b) => b.textContent === t("settings-labs.todos_v2_minutes", { minutes: 60 }))!;
    act(() => digest60Btn.click());
    await flush();
    expect(calls).toContainEqual(expect.objectContaining({
      method: "PUT",
      path: "/api/v1/modules/task-workspace/attention-prefs",
      manager: "assistant",
      body: { digest_window_minutes: 60 },
    }));

    const autoSeenGroup = host.querySelector<HTMLElement>('[data-todos-v2-pref="todos_v2_auto_seen"]')!;
    const offBtn = [...autoSeenGroup.querySelectorAll<HTMLButtonElement>("button")]
      .find((b) => b.textContent === t("settings-labs.todos_v2_auto_seen_off"))!;
    act(() => offBtn.click());
    await flush();
    expect(calls).toContainEqual(expect.objectContaining({
      method: "PUT",
      path: "/api/v1/assistant",
      manager: "assistant",
      body: { todos_v2_auto_seen: "off" },
    }));
  });

  it("isolates state across Manager switches without cross-manager bleed", async () => {
    let resolveAssistantProfile: ((r: Response) => void) | undefined;

    vi.stubGlobal("fetch", vi.fn((input: RequestInfo | URL, init?: RequestInit) => {
      const url = new URL(String(input), "http://hub.example.com");
      const manager = new Headers(init?.headers).get(MANAGER_HEADER);

      if (url.pathname === "/api/v1/modules/task-workspace/workspace-profiles") {
        if (manager === "assistant") {
          return new Promise<Response>((resolve) => {
            resolveAssistantProfile = resolve;
          });
        }
        return json({
          manager: "work",
          workspace_naming_version: WORKSPACE_NAMING_VERSION,
          task_workspace_preference: "prefer-new",
          workspace_rules: {},
          system_defaults: {},
        });
      }
      if (url.pathname === "/api/v1/modules/task-workspace/directions") {
        return json({
          manager,
          directions: [{ id: `dir_${manager}`, name: `Direction for ${manager}` }],
        });
      }
      if (url.pathname === "/api/v1/modules/task-workspace/attention-prefs") {
        return json({ manager, digest_window_minutes: manager === "work" ? 120 : 0 });
      }
      if (url.pathname === "/api/v1/assistant") {
        return json({ manager, todos_v2: true });
      }
      return json({});
    }));

    act(() => root.render(<TaskWorkspaceSettings tab="task-workspace" />));
    await flush();

    // Switch to `work` while `assistant` read is still pending
    act(() => chooseManager("work"));
    await flush();

    // Late response from `assistant` must not overwrite `work`
    await act(async () => {
      resolveAssistantProfile?.(new Response(JSON.stringify({
        manager: "assistant",
        workspace_naming_version: WORKSPACE_NAMING_VERSION,
        task_workspace_preference: "prefer-existing",
      })));
    });
    await flush();

    expect(host.querySelector('[data-task-workspace-settings]')?.getAttribute("data-manager")).toBe("work");
    const prefSelect = host.querySelector<HTMLSelectElement>(
      `select[aria-label="${t("settings-assistantsettings.workspace_preference")}"]`,
    )!;
    expect(prefSelect.value).toBe("prefer-new");
    expect(host.querySelector('[data-direction="dir_work"]')).not.toBeNull();
    expect(host.querySelector('[data-direction="dir_assistant"]')).toBeNull();
  });

  it("renders graceful recovery UI on 404 (unavailable) and 503 (offline)", async () => {
    let status = 404;
    vi.stubGlobal("fetch", vi.fn((input: RequestInfo | URL) => {
      const url = new URL(String(input), "http://hub.example.com");
      if (url.pathname === "/api/v1/modules/task-workspace/workspace-profiles") {
        return json({ error: status === 404 ? "not_found" : "offline" }, status);
      }
      return json({});
    }));

    act(() => root.render(<TaskWorkspaceSettings tab="task-workspace" manager="assistant" />));
    await flush();
    expect(host.querySelector('[data-state="unavailable"]')).not.toBeNull();
    expect(host.textContent).toContain(enTaskWorkspace.settings_unavailable_title);
    expect(host.textContent).toContain(enTaskWorkspace.settings_open_labs);

    status = 503;
    act(() => root.render(<TaskWorkspaceSettings tab="task-workspace" manager="work" />));
    await flush();
    expect(host.querySelector('[data-state="offline"]')).not.toBeNull();
    expect(host.textContent).toContain(enTaskWorkspace.settings_offline_title);
  });
});
