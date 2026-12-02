import { useCallback, useMemo, useState } from "react";
import { credentialOwner } from "../../../lib/api";
import { useExternalRead } from "../../external-sources/useExternalRead";
import { readTodoCategories, type TodoCategorySettings } from "./todo-categories";

export function useTodoCategorySettings(owner: string, manager: string | undefined, active = true) {
  const read = useMemo(() => active ? (signal: AbortSignal) =>
    readTodoCategories(manager, signal, () => owner === credentialOwner()) : null, [owner, manager, active]);
  const { data } = useExternalRead(read);
  const [local, setLocal] = useState<{ read: typeof read; settings: TodoCategorySettings }>();
  const saved = read && local?.read === read ? local.settings : undefined;
  const settings = !data || (saved && saved.revision > data.revision) ? saved : data;
  const accept = useCallback((next: TodoCategorySettings) => {
    if (owner !== credentialOwner()) return;
    setLocal((prev) => prev?.read === read && prev.settings.revision > next.revision ? prev : { read, settings: next });
  }, [owner, read]);
  return { settings, accept };
}

export type TodoCategoryCatalog = ReturnType<typeof useTodoCategorySettings>;
