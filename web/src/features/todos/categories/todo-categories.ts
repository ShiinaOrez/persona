import { t } from "../../../i18n";
import { api, ApiError } from "../../../lib/api";
import { stampedHeaders } from "../../../lib/manager-choice";
import type { TriageSection } from "../../../lib/todo-triage";
import type { Todo } from "../../../lib/todos";
import type { TodoProjectGroup } from "../project-groups";

export const MAX_TODO_CATEGORIES = 8;
export const MAX_CATEGORY_RULES = 12;
export const CATEGORY_RULE_KINDS = ["repository", "project", "source", "keyword", "pattern"] as const;
export const CATEGORY_ORIGINS = ["manual", "chat", "inbox", "github"] as const;
export type TodoCategoryRuleKind = typeof CATEGORY_RULE_KINDS[number];
export type TodoCategoryRule = { kind: TodoCategoryRuleKind; value: string };
export type TodoCategory = { id: string; name: string; hint?: string; paused?: boolean; rules?: TodoCategoryRule[] };
export type TodoCategorySettings = { revision: number; enabled: boolean; use_ai?: boolean; categories: TodoCategory[] };
export type TodoCategoryDraft = Omit<TodoCategory, "id"> & { id?: string };
export type TodoCategorySettingsDraft = Omit<TodoCategorySettings, "categories"> & { categories: TodoCategoryDraft[] };
export type TodoCategoryCorrection = Pick<Todo, "category_id" | "category_source"> & { rule?: TodoCategoryRule };

const path = "/todos/categories";

export async function readTodoCategories(manager: string | undefined, signal: AbortSignal, isAuthContextCurrent: () => boolean) {
  try {
    const cfg = await api<TodoCategorySettings>(path, { headers: stampedHeaders(manager), signal, isAuthContextCurrent });
    return Array.isArray(cfg?.categories) && Number.isInteger(cfg.revision) ? cfg : undefined;
  } catch (error) {
    if (error instanceof ApiError && (error.status === 404 || error.status === 403)) return undefined;
    throw error;
  }
}

export function writeTodoCategories(cfg: TodoCategorySettingsDraft, manager: string | undefined, isAuthContextCurrent: () => boolean) {
  return api<TodoCategorySettings>(path, { method: "PUT", headers: stampedHeaders(manager), json: cfg, isAuthContextCurrent });
}

function todoCategoryPath(todo: Todo) {
  return `/todos/${encodeURIComponent(todo.id)}/category`;
}

export function correctTodoCategory(todo: Todo, category_id: string, isAuthContextCurrent: () => boolean) {
  return api<TodoCategoryCorrection>(todoCategoryPath(todo), {
    method: "PUT", headers: stampedHeaders(todo.manager), json: { category_id }, isAuthContextCurrent,
  });
}

export function learnTodoCategory(todo: Todo, category_id: string, rule: TodoCategoryRule, isAuthContextCurrent: () => boolean) {
  return api<TodoCategorySettings>(`${todoCategoryPath(todo)}/rule`, {
    method: "PUT", headers: stampedHeaders(todo.manager), json: { category_id, rule }, isAuthContextCurrent,
  });
}

export function categoryLabel(id: string, categories: readonly TodoCategory[]) {
  return categories.find((category) => category.id === id)?.name ?? t("todo-categories.uncategorized");
}

/** Categories group rows already placed by the list's projection. The hub decides every row's assignment and status. */
export function groupTodoCategories(
  todos: Todo[],
  categories: readonly TodoCategory[],
  sections: ReadonlyMap<string, TriageSection>,
): TodoProjectGroup[] {
  const known = new Set(categories.map(({ id }) => id));
  const groups = new Map<string, Todo[]>();
  for (const todo of todos) {
    const key = todo.category_id && known.has(todo.category_id) ? todo.category_id : "";
    const rows = groups.get(key);
    if (rows) rows.push(todo);
    else groups.set(key, [todo]);
  }
  return [...categories.map(({ id }) => id), ""].flatMap((id): TodoProjectGroup[] => {
    const rows = groups.get(id);
    if (!rows?.length) return [];
    return [{
      key: `todos-category:${id}`, name: categoryLabel(id, categories), todos: rows, folded: false, area: true,
      state: rows.some((todo) => sections.get(todo.id) === "waiting") ? "needs_you" : "done",
    }];
  });
}
