// Lightweight workspace context card (`tasks.detail` slot, #19908 P4-6).
// Shows effective direction, bound project/repositories (with branch/PR delivery links from Core detail),
// and clickable parent/subtask hierarchy navigation. Leaves a clean `data-workspace-detail-anchor`
// extension seam for P4-7 without rendering any empty or non-functional buttons.
import { useEffect, useMemo, useState, useSyncExternalStore } from "react";
import type { TaskDetailSlotProps } from "../../core/module-host";
import { getCachedTaskList } from "../../features/tasks";
import { t } from "../../i18n";
import { credentialOwner, subscribeCredentialOwner } from "../../lib/api";
import { safeWebURL } from "../../lib/format";
import { parseTodoBoardSectionKey, type TodoBoardProjection } from "../../lib/todo-board-wire";
import { Icon } from "../../ui/icons";
import {
  fetchWorkspaceBoard,
  fetchWorkspaceDirections,
  fetchWorkspaceHierarchy,
  fetchWorkspaceRepositories,
  getCachedWorkspaceSnapshot,
  isWorkspaceModuleUnavailableError,
  resolveTaskWorkspaceContext,
  type WorkspaceDirectionItem,
  type WorkspaceHierarchy,
  type WorkspaceRepositoryItem,
} from "./api";
import { TaskWorkspaceOrchestration, type CandidateTaskOption } from "./TaskWorkspaceOrchestration";
import { useTaskTitleHydration } from "./useTaskTitleHydration";

function bucketName(key: string): string {
  const parsed = parseTodoBoardSectionKey(key);
  switch (parsed) {
    case "needs_you":
      return t("task-workspace.bucket_needs_you");
    case "can_wait":
      return t("task-workspace.bucket_can_wait");
    case "in_progress":
      return t("task-workspace.bucket_in_progress");
    case "pending_review":
      return t("task-workspace.bucket_pending_review");
    case "waiting":
      return t("task-workspace.bucket_waiting");
    case "todo":
      return t("task-workspace.bucket_todo");
    case "someday":
      return t("task-workspace.bucket_someday");
    case "done":
      return t("task-workspace.bucket_done");
    case "cancelled":
      return t("task-workspace.bucket_cancelled");
    default:
      return t("task-workspace.bucket_unknown");
  }
}

export function TaskWorkspaceDetailContext({
  taskId,
  manager,
  detail,
  canWrite,
  onOpenTask,
  onMutated,
}: TaskDetailSlotProps) {
  const owner = useSyncExternalStore(subscribeCredentialOwner, credentialOwner, credentialOwner);
  const initialSnap = getCachedWorkspaceSnapshot(owner, manager);

  const [board, setBoard] = useState<TodoBoardProjection | null>(() => initialSnap?.board ?? null);
  const [directions, setDirections] = useState<WorkspaceDirectionItem[]>(() => initialSnap?.directions ?? []);
  const [repositories, setRepositories] = useState<WorkspaceRepositoryItem[]>(() => initialSnap?.repositories ?? []);
  const [hierarchy, setHierarchy] = useState<WorkspaceHierarchy | null>(null);
  const [moduleUnavailable, setModuleUnavailable] = useState(false);

  useEffect(() => {
    const ac = new AbortController();
    const snap = getCachedWorkspaceSnapshot(owner, manager);
    setBoard(snap?.board ?? null);
    setDirections(snap?.directions ?? []);
    setRepositories(snap?.repositories ?? []);
    setHierarchy(null);
    setModuleUnavailable(false);

    if (!snap?.board) {
      fetchWorkspaceBoard({ manager, signal: ac.signal, owner })
        .then((next) => {
          if (!ac.signal.aborted && credentialOwner() === owner) setBoard(next);
        })
        .catch((err) => {
          if (!ac.signal.aborted && credentialOwner() === owner && isWorkspaceModuleUnavailableError(err)) {
            setModuleUnavailable(true);
          }
        });
    }
    if (!snap?.directions) {
      fetchWorkspaceDirections({ manager, signal: ac.signal, owner })
        .then((list) => {
          if (!ac.signal.aborted && credentialOwner() === owner) setDirections(list);
        })
        .catch(() => {});
    }
    if (!snap?.repositories) {
      fetchWorkspaceRepositories({ manager, signal: ac.signal, owner })
        .then((list) => {
          if (!ac.signal.aborted && credentialOwner() === owner) setRepositories(list);
        })
        .catch(() => {});
    }
    fetchWorkspaceHierarchy(taskId, { manager, signal: ac.signal, owner })
      .then((h) => {
        if (!ac.signal.aborted && credentialOwner() === owner) setHierarchy(h);
      })
      .catch((err) => {
        if (!ac.signal.aborted && credentialOwner() === owner && isWorkspaceModuleUnavailableError(err)) {
          setModuleUnavailable(true);
        }
      });

    return () => ac.abort();
  }, [taskId, manager, owner]);

  const context = useMemo(
    () => resolveTaskWorkspaceContext(taskId, board, directions, repositories),
    [taskId, board, directions, repositories],
  );

  const deliveryLinks = useMemo(
    () => (detail.links ?? []).filter((lk) => lk.role === "delivery"),
    [detail.links],
  );

  const parentId = hierarchy?.part_of?.trim() || "";
  const childIds = useMemo(() => hierarchy?.children ?? [], [hierarchy]);
  const relatedIds = useMemo(() => {
    const ids: string[] = [];
    if (parentId) ids.push(parentId);
    for (const cid of childIds) ids.push(cid);
    return ids;
  }, [parentId, childIds]);

  const { resolveTaskTitle } = useTaskTitleHydration({
    taskIds: relatedIds,
    manager,
    owner,
  });

  const candidateTasks = useMemo<CandidateTaskOption[]>(() => {
    const map = new Map<string, CandidateTaskOption>();
    for (const item of getCachedTaskList(manager)?.tasks ?? []) {
      map.set(item.id, { id: item.id, title: item.title });
    }
    for (const item of getCachedTaskList(undefined)?.tasks ?? []) {
      if (!map.has(item.id)) map.set(item.id, { id: item.id, title: item.title });
    }
    for (const group of board?.status_groups ?? []) {
      for (const entry of group.entries) {
        if (!map.has(entry.todo_id)) {
          map.set(entry.todo_id, { id: entry.todo_id, title: resolveTaskTitle(entry.todo_id) });
        }
      }
    }
    return [...map.values()];
  }, [manager, board, resolveTaskTitle]);

  const hasContext = Boolean(
    context?.direction ||
      context?.projectLabel ||
      (context?.repositories.length ?? 0) > 0 ||
      parentId ||
      childIds.length > 0 ||
      context?.parentTitle ||
      context?.childSummary ||
      deliveryLinks.length > 0,
  );

  // Stay completely absent when this Manager does not serve task-workspace routes (404).
  if (moduleUnavailable && !hasContext) return null;
  if (!hasContext && !hierarchy && !board) return null;

  const parentLabel = context?.parentTitle || (parentId ? resolveTaskTitle(parentId) : "");

  return (
    <section
      className="tasks-core-card flex flex-col gap-2.5"
      data-testid="task-workspace-detail-context"
      data-workspace-detail-anchor="p4-7"
      aria-label={t("task-workspace.detail_context_title")}
    >
      <div className="tasks-core-section-title mb-0">
        <span className="flex items-center gap-1.5">
          <Icon name="layers" size={14} className="text-ink-3" />
          <span>{t("task-workspace.detail_context_title")}</span>
        </span>
        {context?.bucket && (
          <span className="tw-chip" data-testid="tw-detail-bucket">
            {bucketName(context.bucket)}
          </span>
        )}
      </div>

      <div className="flex flex-col gap-2 text-tree-row">
        {context?.direction && (
          <div className="flex flex-wrap items-center gap-2" data-testid="tw-detail-direction">
            <span className="text-submeta font-medium text-ink-3">{t("task-workspace.detail_direction")}</span>
            <span className="tw-chip">
              <Icon name="target" size={11} className="shrink-0 text-ink-3" />
              <span className="truncate">{context.direction.label}</span>
            </span>
          </div>
        )}

        {context?.projectLabel && (
          <div className="flex flex-wrap items-center gap-2" data-testid="tw-detail-project">
            <span className="text-submeta font-medium text-ink-3">{t("task-workspace.detail_project")}</span>
            <span className="tw-chip">
              <Icon name="folder" size={11} className="shrink-0 text-ink-3" />
              <span className="truncate">{context.projectLabel}</span>
            </span>
          </div>
        )}

        {context && context.repositories.length > 0 && (
          <div className="flex flex-wrap items-center gap-1.5" data-testid="tw-detail-repos">
            <span className="text-submeta font-medium text-ink-3">{t("task-workspace.detail_repositories")}</span>
            {context.repositories.map((repo) => {
              const safeUrl = safeWebURL(repo.url);
              return safeUrl ? (
                <a
                  key={repo.id}
                  href={safeUrl}
                  target="_blank"
                  rel="noopener noreferrer"
                  className="tw-context-link"
                >
                  <Icon name="git" size={11} className="shrink-0 text-ink-3" />
                  <span className="truncate">{repo.label}</span>
                  {repo.providerName && <span className="text-ink-3">· {repo.providerName}</span>}
                </a>
              ) : (
                <span key={repo.id} className="tw-chip">
                  <Icon name="git" size={11} className="shrink-0 text-ink-3" />
                  <span className="truncate">{repo.label}</span>
                  {repo.providerName && <span className="text-ink-3">· {repo.providerName}</span>}
                </span>
              );
            })}
          </div>
        )}

        {deliveryLinks.length > 0 && (
          <div className="flex flex-wrap items-center gap-1.5" data-testid="tw-detail-delivery">
            <span className="text-submeta font-medium text-ink-3">{t("task-workspace.detail_delivery_branch")}</span>
            {deliveryLinks.map((lk) => {
              const safeUrl = safeWebURL(lk.url);
              return safeUrl ? (
                <a
                  key={lk.id}
                  href={safeUrl}
                  target="_blank"
                  rel="noopener noreferrer"
                  className="tw-context-link"
                >
                  <Icon name="external" size={11} className="shrink-0 text-ink-3" />
                  <span className="truncate">{lk.label?.trim() || lk.external_ref}</span>
                  {lk.delivery_state && <span className="text-ink-3">· {lk.delivery_state}</span>}
                </a>
              ) : (
                <span key={lk.id} className="tw-chip">
                  <span className="truncate">{lk.label?.trim() || lk.external_ref}</span>
                  {lk.delivery_state && <span className="text-ink-3">· {lk.delivery_state}</span>}
                </span>
              );
            })}
          </div>
        )}

        {(parentId || context?.parentTitle) && (
          <div className="flex flex-wrap items-center gap-1.5" data-testid="tw-detail-parent">
            <span className="text-submeta font-medium text-ink-3">{t("task-workspace.detail_parent")}</span>
            {parentId ? (
              <button
                type="button"
                className="tw-context-link"
                onClick={() => onOpenTask(parentId, manager)}
              >
                <Icon name="layers" size={11} className="shrink-0 text-ink-3" />
                <span className="truncate">{parentLabel}</span>
              </button>
            ) : (
              <span className="tw-chip">
                <Icon name="layers" size={11} className="shrink-0 text-ink-3" />
                <span className="truncate">{context?.parentTitle}</span>
              </span>
            )}
          </div>
        )}

        {(childIds.length > 0 || context?.childSummary) && (
          <div className="flex flex-wrap items-center gap-1.5" data-testid="tw-detail-children">
            <span className="text-submeta font-medium text-ink-3">{t("task-workspace.detail_children")}</span>
            {context?.childSummary && (
              <span className="tw-chip tabular-nums">
                {t("task-workspace.child_progress", {
                  done: context.childSummary.done,
                  total: context.childSummary.total,
                })}
              </span>
            )}
            {childIds.map((cid) => {
              const title = resolveTaskTitle(cid);
              return (
                <button
                  key={cid}
                  type="button"
                  className="tw-context-link tw-max-link-lg"
                  title={title}
                  onClick={() => onOpenTask(cid, manager)}
                >
                  <span className="truncate">{title}</span>
                </button>
              );
            })}
          </div>
        )}
        <TaskWorkspaceOrchestration
          taskId={taskId}
          manager={manager}
          owner={owner}
          detail={detail}
          canWrite={canWrite}
          hierarchy={hierarchy}
          candidateTasks={candidateTasks}
          resolveTitle={resolveTaskTitle}
          onOpenTask={onOpenTask}
          onHierarchyChanged={setHierarchy}
          onMutated={onMutated}
        />
      </div>
    </section>
  );
}
