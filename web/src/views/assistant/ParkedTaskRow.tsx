import { useId, useMemo, useState } from "react";
import { t } from "../../i18n";
import { openTask } from "../../lib/handoff";
import type { RunningItem, RunningTask } from "../../lib/assistant-entries";
import { compareWaitAge } from "../../lib/task-wait";
import { openMergePRs } from "../../lib/todo-triage";
import type { Todo } from "../../lib/todos";
import { Icon } from "../../ui/icons";
import { cx, useNow } from "../../ui/atoms";
import { TaskWaitInfo } from "./TaskWaitInfo";

// The Finished tray's rows (#10922) load in this chunk too: one lazy entry for the trays drawn on intent, not one each.
export { FinishedTaskRows } from "./FinishedTaskRows";

export interface ParkedTaskGroup {
  item: RunningTask;
  subtasks: RunningTask[];
}

/**
 * Deduplicates parked `part_of` descendants under their highest visible parked ancestor while keeping orphan parked
 * subtasks top-level. Defends against self-references and cycles so no parked task is ever dropped or loops forever.
 */
export function groupParkedTasks(
  items: readonly RunningItem[],
  now: number,
  allTodos?: readonly Todo[],
): ParkedTaskGroup[] {
  const sorted = items
    .filter((item): item is RunningTask => item.kind === "task")
    .sort((a, b) => compareWaitAge(a.todo, b.todo, now));

  const parkedById = new Map<string, RunningTask>();
  for (const item of sorted) {
    if (!parkedById.has(item.todo.id)) parkedById.set(item.todo.id, item);
  }
  const allById = new Map<string, Todo>();
  if (allTodos) {
    for (const todo of allTodos) allById.set(todo.id, todo);
  }
  for (const [id, item] of parkedById) {
    if (!allById.has(id)) allById.set(id, item.todo);
  }

  const rootCache = new Map<string, string>();
  const resolveRoot = (startId: string): string => {
    const cached = rootCache.get(startId);
    if (cached !== undefined) return cached;

    const path: string[] = [];
    const seen = new Map<string, number>();
    let curr: string | undefined = startId;
    let cycleAt = -1;
    while (curr) {
      const hit = seen.get(curr);
      if (hit !== undefined) {
        cycleAt = hit;
        break;
      }
      seen.set(curr, path.length);
      path.push(curr);
      const parentId: string | undefined = allById.get(curr)?.part_of?.trim();
      curr = parentId && allById.has(parentId) ? parentId : undefined;
    }

    let root = startId;
    if (cycleAt === 0) {
      // Self-reference or cycle member: keep top-level so neither member hides the other.
      root = startId;
    } else if (cycleAt > 0) {
      // Tail into a cycle: attach to the first parked cycle member (guaranteed top-level), or highest parked node before the cycle.
      let found: string | undefined;
      for (let i = cycleAt; i < path.length; i++) {
        if (parkedById.has(path[i])) {
          found = path[i];
          break;
        }
      }
      if (!found) {
        for (let i = cycleAt - 1; i >= 0; i--) {
          if (parkedById.has(path[i])) {
            found = path[i];
            break;
          }
        }
      }
      root = found ?? startId;
    } else {
      for (let i = path.length - 1; i >= 0; i--) {
        if (parkedById.has(path[i])) {
          root = path[i];
          break;
        }
      }
    }

    rootCache.set(startId, root);
    return root;
  };

  const groupsById = new Map<string, ParkedTaskGroup>();
  const groups: ParkedTaskGroup[] = [];
  const deferredChildren: { rootId: string; item: RunningTask }[] = [];

  for (const item of sorted) {
    const id = item.todo.id;
    if (parkedById.get(id) !== item) continue;
    const rootId = resolveRoot(id);
    if (rootId === id) {
      const group: ParkedTaskGroup = { item, subtasks: [] };
      groupsById.set(id, group);
      groups.push(group);
    } else {
      deferredChildren.push({ rootId, item });
    }
  }

  for (const { rootId, item } of deferredChildren) {
    const parentGroup = groupsById.get(rootId);
    if (parentGroup) parentGroup.subtasks.push(item);
    else groups.push({ item, subtasks: [] });
  }

  return groups;
}

/** The tray already loads waiting rows on demand; keep their ordering and parent-child folding on that same lazy boundary. */
export function ParkedTaskRows({ items, todos }: { items: readonly RunningItem[]; todos?: readonly Todo[] }) {
  const now = useNow(60_000);
  const groups = useMemo(() => groupParkedTasks(items, now, todos), [items, now, todos]);
  return <>{groups.map((group) => <ParkedTaskGroupRow key={group.item.key} item={group.item} subtasks={group.subtasks} />)}</>;
}

function ParkedTaskGroupRow({ item, subtasks }: { item: RunningTask; subtasks: readonly RunningTask[] }) {
  const [open, setOpen] = useState(false);
  const subtasksId = useId();
  if (!subtasks.length) return <ParkedTaskRow todo={item.todo} countsOpen={item.countsOpen} />;
  return (
    <div data-parked-group={item.todo.id}>
      <ParkedTaskRow
        todo={item.todo}
        countsOpen={item.countsOpen}
        subtaskCount={subtasks.length}
        subtasksExpanded={open}
        subtasksId={subtasksId}
        onToggleSubtasks={() => setOpen((was) => !was)}
      />
      {open && (
        <div id={subtasksId} data-parked-subtasks={item.todo.id} className="divide-y divide-line/60 border-t border-line/60 bg-field/40 pl-6">
          {subtasks.map((child) => <ParkedTaskRow key={child.key} todo={child.todo} countsOpen={child.countsOpen} />)}
        </div>
      )}
    </div>
  );
}

/** Preserve the dedicated waiting tray's row contract and group membership. */
export function ParkedTaskRow({
  todo,
  countsOpen,
  subtaskCount = 0,
  subtasksExpanded = false,
  subtasksId,
  onToggleSubtasks,
}: {
  todo: Todo;
  countsOpen: boolean;
  subtaskCount?: number;
  subtasksExpanded?: boolean;
  subtasksId?: string;
  onToggleSubtasks?: () => void;
}) {
  const prs = todo.wait == null ? openMergePRs(todo, Date.now()) : [];
  const isPR = todo.wait?.kind === "pr_merge" || prs.length > 0;
  return (
    <div data-parked-task-row={todo.id} data-counts-open={countsOpen ? "true" : "false"}
      data-pr-waiting-row={isPR ? todo.id : undefined} className="flex items-start gap-2 px-3 py-2.5">
      <span data-task-mark="waiting" className="mt-0.5 shrink-0 text-ink-3"><Icon name={isPR ? "pullRequest" : "clock"} /></span>
      <div className="min-w-0 flex-1">
        <div className="flex min-w-0 items-center gap-2">
          <button type="button" data-pr-task-link={isPR ? todo.id : undefined} onClick={() => openTask(todo.id)}
            className="block min-w-11 max-w-full truncate text-left text-sm font-medium hover:underline pointer-coarse:min-h-11">{todo.title}</button>
          {subtaskCount > 0 && onToggleSubtasks && (
            <button
              type="button"
              data-parked-subtasks-toggle={todo.id}
              aria-expanded={subtasksExpanded}
              aria-controls={subtasksId}
              onClick={onToggleSubtasks}
              className="touch-hit ml-auto inline-flex shrink-0 items-center gap-1 whitespace-nowrap rounded-chip bg-field px-2 py-0.5 text-xs text-ink-2 hover:bg-hover hover:text-ink pointer-coarse:min-h-11"
            >
              <span>{t("task-wait.parked_subtasks", { count: subtaskCount })}</span>
              <Icon name="chevron" size={12} className={cx("transition-transform", subtasksExpanded && "rotate-180")} />
            </button>
          )}
        </div>
        <TaskWaitInfo todo={todo} merges={prs} />
      </div>
    </div>
  );
}
