import { useState } from "react";
import { t } from "../../../i18n";
import { credentialOwner, errorText } from "../../../lib/api";
import { sameManager } from "../../../lib/manager-choice";
import { getState, putTodo, refreshTodos } from "../../../lib/store";
import type { Todo } from "../../../lib/todos";
import { Button, IconButton, Menu, Spinner, useMenu } from "../../../ui/atoms";
import { Icon } from "../../../ui/icons";
import type { MenuItem } from "../../../ui/menu-model";
import { categoryLabel, correctTodoCategory, learnTodoCategory, type TodoCategoryCorrection } from "./todo-categories";
import { useTodoCategorySettings, type TodoCategoryCatalog } from "./useTodoCategorySettings";

export function TodoCategoryEditor({ todo, owner, shownManager, catalog }: {
  todo: Todo;
  owner: string;
  shownManager?: string;
  catalog: TodoCategoryCatalog;
}) {
  const other = !sameManager(todo.manager ?? shownManager, shownManager);
  const linked = useTodoCategorySettings(owner, todo.manager, other);
  const target = other ? linked : catalog;
  const [busy, setBusy] = useState(false);
  const [pending, setPending] = useState<string>();
  const [correction, setCorrection] = useState<{ from: string | undefined; source: Todo["category_source"]; saved: TodoCategoryCorrection }>();
  const [ruleSaved, setRuleSaved] = useState(false);
  const [error, setError] = useState<string>();
  const menu = useMenu();
  const categories = target.settings?.categories;
  if (!categories?.length || todo.kind === "concern") return null;

  const local = correction?.from === todo.category_id && correction?.source === todo.category_source ? correction?.saved : undefined;
  const currentID = local ? local.category_id : todo.category_id;
  const id = pending ?? currentID ?? "";
  const label = categoryLabel(id, categories);
  const proposal = correction?.saved.category_id && correction.saved.category_id === id && correction.saved.rule;
  const currentOwner = () => owner === credentialOwner();

  const choose = async (next: string) => {
    setPending(next);
    setBusy(true);
    setRuleSaved(false);
    setError(undefined);
    try {
      const saved = await correctTodoCategory(todo, next, currentOwner);
      if (!currentOwner()) return;
      setCorrection({ from: todo.category_id, source: todo.category_source, saved });
      const current = getState().todos.find((row) => row.id === todo.id && sameManager(row.manager, todo.manager));
      if (current) putTodo({ ...current, category_id: saved.category_id, category_source: saved.category_source });
      void refreshTodos({ coalesce: true, invalidate: true });
    } catch (cause) {
      if (currentOwner()) setError(errorText(cause));
    } finally {
      setPending(undefined);
      setBusy(false);
    }
  };
  const saveRule = async () => {
    if (!proposal || busy) return;
    setBusy(true);
    setError(undefined);
    try {
      const updated = await learnTodoCategory(todo, id, proposal, currentOwner);
      if (!currentOwner()) return;
      target.accept(updated);
      setRuleSaved(true);
      setCorrection((previous) => previous && { ...previous, saved: { ...previous.saved, rule: undefined } });
    } catch (cause) {
      if (currentOwner()) setError(errorText(cause));
    } finally {
      setBusy(false);
    }
  };
  const items: MenuItem[] = [
    ...categories.map((category): MenuItem => ({
      key: category.id, label: category.name, checked: category.id === id, radio: true, onSelect: () => choose(category.id),
    })),
    { key: "none", label: t("todo-categories.uncategorized"), checked: !id, radio: true, onSelect: () => choose("") },
  ];
  const source = local?.category_source ?? todo.category_source;
  const sourceLabel = source === "manual" || source === "auto_rule" || source === "auto_ai"
    ? t(`todo-categories.assigned_${source}`) : undefined;
  return (
    <div className="mt-3 flex flex-col items-start gap-2" data-testid="todo-category-editor">
      <button
        type="button"
        aria-label={t("todo-categories.edit_label", { name: label })}
        aria-haspopup="menu"
        aria-expanded={!!menu.anchor}
        aria-busy={busy || undefined}
        onClick={menu.open}
        disabled={busy}
        title={sourceLabel}
        className="touch-hit inline-flex h-8 max-w-full items-center gap-1.5 rounded-control bg-inset px-2.5 text-submeta font-medium text-ink-2 shadow-hairline hover:bg-hover focus-visible:outline-2 focus-visible:outline-accent"
      >
        {pending !== undefined ? <Spinner /> : <Icon name="tag" size={12} className="shrink-0" />}
        <span className="min-w-0 truncate">{label}</span>
        <Icon name="chevron" size={10} className="shrink-0 opacity-60" />
      </button>
      {menu.anchor && <Menu anchor={menu.anchor} onClose={menu.close} items={items} />}
      {proposal && (
        <div className="flex w-full flex-wrap items-center gap-x-2 gap-y-1 rounded-card bg-inset p-2.5">
          <p className="min-w-0 flex-1 break-words text-meta text-ink-2">{t(`todo-categories.suggest_${proposal.kind}`, { value: proposal.value })}</p>
          <Button size="sm" onClick={() => void saveRule()} busy={busy}>{t("todo-categories.save_rule")}</Button>
          <IconButton icon="x" label={t("todo-categories.dismiss_rule")} disabled={busy} onClick={() => {
            setCorrection((previous) => previous && { ...previous, saved: { ...previous.saved, rule: undefined } });
          }} />
        </div>
      )}
      {ruleSaved && <p role="status" className="text-meta text-ink-2">{t("todo-categories.rule_saved")}</p>}
      {error && <p role="alert" className="text-meta text-red">{error}</p>}
    </div>
  );
}
