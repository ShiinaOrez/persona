// Multi-bucket Task Workspace board (`tasks.page` slot, #19908 P4-6).
// Talks to `GET /api/v1/modules/task-workspace/board` (plus directions/repositories catalogs for
// stable filter options), aligns with `todos_v2` status buckets while excluding pure personal errands,
// supports Direction / Repository / Stale filtering, degrades gracefully on 404/offline, and opens
// Core `/tasks/:id` (`TaskDetailView`) on click.
import { useCallback, useEffect, useMemo, useState, useSyncExternalStore } from "react";
import type { TasksPageSlotProps } from "../../core/module-host";
import { getCachedTaskDetail, taskCompositeKey, type TaskSummary } from "../../features/tasks";
import { formatDate, t } from "../../i18n";
import { credentialOwner, errorText, subscribeCredentialOwner } from "../../lib/api";
import { ago } from "../../lib/format";
import { parseTodoBoardSectionKey, type TodoBoardEntry, type TodoBoardProjection } from "../../lib/todo-board-wire";
import { Button, IconButton, Loading } from "../../ui/atoms";
import { Icon } from "../../ui/icons";
import {
  buildDirectionOptions,
  buildRepositoryOptions,
  DEFAULT_STALE_HOURS,
  fetchWorkspaceBoard,
  fetchWorkspaceDirections,
  fetchWorkspaceRepositories,
  fetchWorkspaceWriteConflicts,
  getCachedWorkspaceSnapshot,
  isWorkspaceManagerOfflineError,
  isWorkspaceModuleUnavailableError,
  parseStaleHours,
  type WorkspaceDirectionItem,
  type WorkspaceRepositoryItem,
  type WorkspaceWriteConflict,
} from "./api";
import {
  WorkspaceConflictsPanel,
  WorkspaceDecisionsPanel,
  WorkspaceMaintenancePanel,
  WorkspaceMergeTrainPanel,
  type WorkspaceTaskOption,
} from "./TaskWorkspaceGovernance";
import { useTaskTitleHydration } from "./useTaskTitleHydration";

type CockpitView = "board" | "decisions" | "conflicts" | "mergetrain" | "maintenance";

type BucketTone = "attention" | "ai" | "green" | "orange" | "muted";

const CLOSED_BUCKETS: ReadonlySet<string> = new Set(["done", "cancelled"]);
const MAX_COLD_HYDRATE = 12;

function bucketLabel(key: string): string {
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

function bucketTone(key: string): BucketTone {
  const parsed = parseTodoBoardSectionKey(key);
  switch (parsed) {
    case "needs_you":
      return "attention";
    case "pending_review":
      return "ai";
    case "in_progress":
    case "done":
      return "green";
    case "waiting":
    case "can_wait":
      return "orange";
    default:
      return "muted";
  }
}

export function TaskWorkspaceBoard({
  selectedId,
  manager,
  detailManager,
  tasks,
  canWrite,
  narrow,
  refreshTick,
  onSelectTask,
  onSwitchToBasic,
  onRefresh,
  onNewTask,
  onToggleSidebar,
  composerSlot,
  detailPane,
}: TasksPageSlotProps) {
  const owner = useSyncExternalStore(subscribeCredentialOwner, credentialOwner, credentialOwner);
  const currentScope = `${owner}\u0000${manager?.trim() || ""}`;
  const initialSnap = getCachedWorkspaceSnapshot(owner, manager);

  const [boardState, setBoardState] = useState<{ scope: string; data: TodoBoardProjection | null }>(() => ({
    scope: currentScope,
    data: initialSnap?.board ?? null,
  }));
  const [directions, setDirections] = useState<WorkspaceDirectionItem[]>(() => initialSnap?.directions ?? []);
  const [repositories, setRepositories] = useState<WorkspaceRepositoryItem[]>(() => initialSnap?.repositories ?? []);
  const [loading, setLoading] = useState(!initialSnap?.board);
  const [boardError, setBoardError] = useState<unknown>(null);
  const [localRefresh, setLocalRefresh] = useState(0);

  // Filters
  const [directionFilter, setDirectionFilter] = useState("");
  const [repositoryFilter, setRepositoryFilter] = useState("");
  const [staleOnly, setStaleOnly] = useState(false);
  const [staleHoursDraft, setStaleHoursDraft] = useState(() => String(DEFAULT_STALE_HOURS));
  const [staleHours, setStaleHours] = useState<number>(DEFAULT_STALE_HOURS);
  const [staleHoursInvalid, setStaleHoursInvalid] = useState(false);

  // Closed buckets collapse by default; user toggles are preserved while on the board.
  const [collapsed, setCollapsed] = useState<Record<string, boolean>>({ done: true, cancelled: true });

  // Progressive-disclosure cockpit view (defaults to the focused Board view).
  const [cockpitView, setCockpitView] = useState<CockpitView>("board");
  const [writeConflicts, setWriteConflicts] = useState<WorkspaceWriteConflict[]>([]);
  const [conflictsLoading, setConflictsLoading] = useState(false);
  const [conflictsError, setConflictsError] = useState<unknown>(null);
  const [conflictsReload, setConflictsReload] = useState(0);
  const [liveDecisionCount, setLiveDecisionCount] = useState<number | null>(null);

  const hasActiveFilters = Boolean(directionFilter || repositoryFilter || staleOnly);
  const scopeMatches = boardState.scope === currentScope;
  const board = scopeMatches ? boardState.data : (initialSnap?.board ?? null);
  const isColdLoading = (loading || !scopeMatches) && !board;

  // Reset scope-specific filter selections when owner or target manager changes.
  useEffect(() => {
    const snap = getCachedWorkspaceSnapshot(owner, manager);
    setBoardState({ scope: currentScope, data: snap?.board ?? null });
    setDirections(snap?.directions ?? []);
    setRepositories(snap?.repositories ?? []);
    setBoardError(null);
    setLoading(!snap?.board);
    setDirectionFilter("");
    setRepositoryFilter("");
    setStaleOnly(false);
    setCockpitView("board");
    setWriteConflicts([]);
    setConflictsError(null);
    setLiveDecisionCount(null);
  }, [owner, manager, currentScope]);

  // Fetch active write-scope conflicts so the toolbar badge reflects live conflicts without opening a drawer.
  useEffect(() => {
    const ac = new AbortController();
    setConflictsLoading(true);
    setConflictsError(null);
    fetchWorkspaceWriteConflicts({ manager, signal: ac.signal, owner })
      .then((res) => {
        if (ac.signal.aborted || credentialOwner() !== owner) return;
        setWriteConflicts(res.conflicts);
        setConflictsLoading(false);
      })
      .catch((err) => {
        if (ac.signal.aborted || credentialOwner() !== owner) return;
        // 404 when task-workspace is disabled on this Manager is handled by board unavailable state.
        if (isWorkspaceModuleUnavailableError(err)) {
          setWriteConflicts([]);
          setConflictsLoading(false);
          return;
        }
        setConflictsError(err);
        setConflictsLoading(false);
      });
    return () => ac.abort();
  }, [owner, manager, refreshTick, localRefresh, conflictsReload]);

  // Fetch directions & repositories catalogs for complete filter pickers (non-fatal if absent).
  useEffect(() => {
    const ac = new AbortController();
    fetchWorkspaceDirections({ manager, signal: ac.signal, owner })
      .then((list) => {
        if (!ac.signal.aborted && credentialOwner() === owner) setDirections(list);
      })
      .catch(() => {
        // Board projection groups remain available as fallback options.
      });
    fetchWorkspaceRepositories({ manager, signal: ac.signal, owner })
      .then((list) => {
        if (!ac.signal.aborted && credentialOwner() === owner) setRepositories(list);
      })
      .catch(() => {
        // Board project_groups repositories remain available as fallback options.
      });
    return () => ac.abort();
  }, [owner, manager, refreshTick, localRefresh]);

  // Fetch the multi-bucket board projection from /api/v1/modules/task-workspace/board.
  useEffect(() => {
    const ac = new AbortController();
    const snap = getCachedWorkspaceSnapshot(owner, manager);
    setBoardError(null);
    setLoading((prev) => prev || (!snap?.board && !hasActiveFilters) || !board);

    fetchWorkspaceBoard({
      manager,
      direction: directionFilter || undefined,
      repository: repositoryFilter || undefined,
      stale: staleOnly,
      staleHours: staleOnly ? staleHours : undefined,
      signal: ac.signal,
      owner,
    })
      .then((next) => {
        if (ac.signal.aborted || credentialOwner() !== owner) return;
        setBoardState({ scope: currentScope, data: next });
        setBoardError(null);
        setLoading(false);
      })
      .catch((err) => {
        if (ac.signal.aborted || credentialOwner() !== owner) return;
        setBoardError(err);
        setLoading(false);
      });

    return () => ac.abort();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [owner, manager, currentScope, directionFilter, repositoryFilter, staleOnly, staleHours, refreshTick, localRefresh]);

  const taskById = useMemo(() => {
    const map = new Map<string, TaskSummary>();
    for (const item of tasks) {
      if (!map.has(item.id)) map.set(item.id, item);
    }
    return map;
  }, [tasks]);

  const visibleHydrateIds = useMemo(() => {
    if (!board) return [];
    const ids: string[] = [];
    for (const group of board.status_groups) {
      if (CLOSED_BUCKETS.has(group.key) && collapsed[group.key] !== false) continue;
      for (const entry of group.entries) {
        ids.push(entry.todo_id);
      }
    }
    return ids;
  }, [board, collapsed]);

  const { hydratedById: hydratedTitles, resolveTaskTitle } = useTaskTitleHydration({
    taskIds: visibleHydrateIds,
    manager,
    owner,
    knownTasks: taskById,
    maxBatch: MAX_COLD_HYDRATE,
  });

  // Direction & repository lookup maps from the board projection.
  const directionByTask = useMemo(() => {
    const map = new Map<string, { id: string; label: string }>();
    const catalogById = new Map(directions.map((d) => [d.id, d.name?.trim() || d.title?.trim() || d.id]));
    for (const dg of board?.direction_groups ?? []) {
      const id = dg.direction_id?.trim();
      if (!id) continue;
      const label = dg.label?.trim() || catalogById.get(id) || id;
      for (const tid of dg.todo_ids) {
        if (!map.has(tid)) map.set(tid, { id, label });
      }
    }
    return map;
  }, [board, directions]);

  const reposByTask = useMemo(() => {
    const map = new Map<string, { id: string; label: string }[]>();
    for (const pg of board?.project_groups ?? []) {
      const repos = (pg.repositories ?? []).filter((r) => r.repo_id?.trim());
      if (!repos.length) continue;
      for (const tid of pg.todo_ids) {
        const list = map.get(tid) ?? [];
        for (const r of repos) {
          if (!list.some((existing) => existing.id === r.repo_id)) {
            list.push({ id: r.repo_id, label: r.label?.trim() || r.repo_id });
          }
        }
        map.set(tid, list);
      }
    }
    return map;
  }, [board]);

  const pendingDecisionByTask = useMemo(() => {
    const map = new Map<string, string>();
    for (const item of board?.pending_decisions ?? []) {
      if (item.todo_id && !map.has(item.todo_id)) {
        map.set(item.todo_id, item.ask?.verdict?.trim() || "");
      }
    }
    return map;
  }, [board]);

  const unfilteredSnap = getCachedWorkspaceSnapshot(owner, manager);
  const directionOptions = useMemo(
    () => buildDirectionOptions(unfilteredSnap?.board ?? board, directions),
    [unfilteredSnap?.board, board, directions],
  );
  const repositoryOptions = useMemo(
    () => buildRepositoryOptions(unfilteredSnap?.board ?? board, repositories),
    [unfilteredSnap?.board, board, repositories],
  );

  const visibleBuckets = useMemo(() => {
    if (!board) return [];
    return board.status_groups.filter((g) => g.total_count > 0 || g.entries.length > 0);
  }, [board]);

  const workspaceTaskOptions = useMemo<WorkspaceTaskOption[]>(() => {
    const seen = new Set<string>();
    const options: WorkspaceTaskOption[] = [];
    const sourceBoard = unfilteredSnap?.board ?? board;
    for (const group of sourceBoard?.status_groups ?? []) {
      for (const entry of group.entries) {
        if (seen.has(entry.todo_id)) continue;
        seen.add(entry.todo_id);
        const title = resolveTaskTitle(entry.todo_id, entry.todo_id);
        options.push({
          id: entry.todo_id,
          title,
          directionLabel: directionByTask.get(entry.todo_id)?.label,
          parentTitle: entry.parent_title,
        });
      }
    }
    for (const item of tasks) {
      if (seen.has(item.id)) continue;
      seen.add(item.id);
      options.push({
        id: item.id,
        title: item.title,
        directionLabel: directionByTask.get(item.id)?.label,
      });
    }
    return options;
  }, [unfilteredSnap?.board, board, tasks, resolveTaskTitle, directionByTask]);

  const pendingDecisionCount = liveDecisionCount ?? board?.pending_decisions?.length ?? 0;

  const resolveBoardTaskTitle = useCallback(
    (id: string) => resolveTaskTitle(id, id),
    [resolveTaskTitle],
  );

  const handleRefresh = useCallback(() => {
    setLocalRefresh((n) => n + 1);
    onRefresh();
  }, [onRefresh]);

  const handleResetFilters = useCallback(() => {
    setDirectionFilter("");
    setRepositoryFilter("");
    setStaleOnly(false);
    setStaleHoursDraft(String(DEFAULT_STALE_HOURS));
    setStaleHours(DEFAULT_STALE_HOURS);
    setStaleHoursInvalid(false);
  }, []);

  const handleStaleHoursChange = (raw: string) => {
    setStaleHoursDraft(raw);
    const parsed = parseStaleHours(raw);
    if (parsed === undefined) {
      setStaleHoursInvalid(true);
      return;
    }
    setStaleHoursInvalid(false);
    setStaleHours(parsed);
  };

  const toggleBucket = (key: string) => {
    setCollapsed((prev) => ({ ...prev, [key]: !prev[key] }));
  };

  const renderEntryCard = (entry: TodoBoardEntry) => {
    const id = entry.todo_id;
    const summary = taskById.get(id);
    const cachedDetail = getCachedTaskDetail(manager, id)?.detail.task;
    const hydrated = hydratedTitles[id];
    const title = summary?.title || cachedDetail?.title || hydrated?.title || t("task-workspace.untitled_task");
    const taskManager = summary?.manager || cachedDetail?.manager || hydrated?.manager || manager;
    const updatedAt = summary?.updated_at || cachedDetail?.updated_at || hydrated?.updated_at;
    const waitReason = summary?.wait?.reason?.trim() || hydrated?.waitReason?.trim() || "";
    const dir = directionByTask.get(id);
    const repos = reposByTask.get(id) ?? [];
    const decisionPrompt = pendingDecisionByTask.get(id);
    const isSelected = Boolean(
      selectedId &&
        taskCompositeKey(detailManager, selectedId) === taskCompositeKey(taskManager || detailManager, id),
    );

    return (
      <button
        key={id}
        type="button"
        className="tw-card"
        data-tw-task={id}
        data-selected={isSelected ? "true" : "false"}
        aria-current={isSelected ? "true" : undefined}
        onClick={() => onSelectTask(id, taskManager)}
      >
        <div className="flex items-baseline justify-between gap-2">
          <span className="min-w-0 flex-1 truncate text-sm font-medium text-ink" title={title}>
            {title}
          </span>
          {updatedAt && (
            <span className="shrink-0 text-submeta text-ink-3 tabular-nums">
              {ago(updatedAt) || formatDate(updatedAt)}
            </span>
          )}
        </div>

        {entry.parent_title && (
          <div className="flex items-center gap-1 text-submeta text-ink-3">
            <Icon name="layers" size={11} className="shrink-0" />
            <span className="truncate">{t("task-workspace.parent_hint", { title: entry.parent_title })}</span>
          </div>
        )}

        <div className="flex flex-wrap items-center gap-1.5">
          {decisionPrompt !== undefined && (
            <span className="tw-chip" data-tone="attention" data-testid="tw-decision-chip">
              {t("task-workspace.pending_decision")}
            </span>
          )}
          {dir && dir.id !== directionFilter && (
            <span className="tw-chip" data-testid="tw-direction-chip" title={dir.label}>
              <Icon name="target" size={11} className="shrink-0 text-ink-3" />
              <span className="truncate">{dir.label}</span>
            </span>
          )}
          {repos.length > 0 && (
            <span className="tw-chip" data-testid="tw-repo-chip" title={repos.map((r) => r.label).join(", ")}>
              <Icon name="git" size={11} className="shrink-0 text-ink-3" />
              <span className="truncate">{repos[0]!.label}</span>
              {repos.length > 1 && (
                <span className="shrink-0 text-ink-3">
                  {t("task-workspace.more_repos", { count: repos.length - 1 })}
                </span>
              )}
            </span>
          )}
          {entry.child_summary && entry.child_summary.total > 0 && (
            <span className="tw-chip tabular-nums" data-testid="tw-child-progress">
              <span>
                {t("task-workspace.child_progress", {
                  done: entry.child_summary.done,
                  total: entry.child_summary.total,
                })}
              </span>
              {entry.child_summary.needs_you > 0 && (
                <span className="font-medium text-attention">
                  {t("task-workspace.child_needs_you", { count: entry.child_summary.needs_you })}
                </span>
              )}
            </span>
          )}
          {(entry.folded_count ?? 0) > 0 && (
            <span className="tw-chip tabular-nums">
              {t("task-workspace.folded_more", { count: entry.folded_count ?? 0 })}
            </span>
          )}
          {waitReason && (
            <span className="min-w-0 truncate text-submeta text-ink-2">{waitReason}</span>
          )}
        </div>
      </button>
    );
  };

  const showBoardPane = !narrow || !selectedId;
  const showDetailPane = !narrow || Boolean(selectedId);
  const activeError = scopeMatches ? boardError : null;
  const unavailable = isWorkspaceModuleUnavailableError(activeError);
  const offline = isWorkspaceManagerOfflineError(activeError);

  return (
    <div className="tw-shell @container" data-testid="task-workspace-board">
      <div className="tw-body">
        {showBoardPane && (
          <section className="tw-board-pane" aria-label={t("task-workspace.title")}>
            <header className="tw-header">
              <div className="flex min-w-0 items-center gap-2">
                {onToggleSidebar && (
                  <IconButton icon="sidebar" label={t("app.sidebar")} onClick={onToggleSidebar} className="lg:hidden" />
                )}
                <div className="min-w-0">
                  <h1 className="truncate text-base font-semibold text-ink">{t("task-workspace.title")}</h1>
                  {board && !unavailable && (
                    <p className="truncate text-submeta text-ink-3 tabular-nums" data-testid="tw-counts-summary">
                      {t("task-workspace.subtitle_counts", {
                        open: board.counts.open_total,
                        needs_you: board.counts.needs_you,
                        done: board.counts.done,
                      })}
                    </p>
                  )}
                </div>
              </div>
              <div className="flex shrink-0 items-center gap-1.5">
                <Button
                  tone="quiet"
                  size="sm"
                  icon="menu"
                  aria-label={t("task-workspace.view_basic")}
                  title={t("task-workspace.view_basic")}
                  testId="tw-switch-basic"
                  onClick={onSwitchToBasic}
                >
                  <span className="tw-basic-label">{t("task-workspace.view_basic")}</span>
                </Button>
                <IconButton icon="retry" label={t("task-workspace.refresh")} onClick={handleRefresh} />
                {canWrite && onNewTask && !unavailable && (
                  <Button tone="primary" size="sm" icon="plus" onClick={onNewTask}>
                    {t("task-workspace.new_task")}
                  </Button>
                )}
              </div>
            </header>

            {composerSlot}

            {!unavailable && (
              <nav className="tw-cockpit-bar" role="tablist" aria-label={t("task-workspace.cockpit_nav_label")} data-testid="tw-cockpit-bar">
                <button
                  type="button"
                  role="tab"
                  aria-selected={cockpitView === "board"}
                  data-testid="tw-tab-board"
                  onClick={() => setCockpitView("board")}
                  className="tw-cockpit-tab"
                >
                  <Icon name="grid" size={12} className="shrink-0" />
                  <span>{t("task-workspace.tab_board")}</span>
                </button>
                <button
                  type="button"
                  role="tab"
                  aria-selected={cockpitView === "decisions"}
                  data-testid="tw-tab-decisions"
                  onClick={() => setCockpitView("decisions")}
                  className="tw-cockpit-tab"
                >
                  <Icon name="checklist" size={12} className="shrink-0" />
                  <span>{t("task-workspace.tab_decisions")}</span>
                  {pendingDecisionCount > 0 && (
                    <span className="tw-tab-badge" data-tone="attention" data-testid="tw-tab-decisions-count">
                      {pendingDecisionCount}
                    </span>
                  )}
                </button>
                <button
                  type="button"
                  role="tab"
                  aria-selected={cockpitView === "conflicts"}
                  data-testid="tw-tab-conflicts"
                  onClick={() => setCockpitView("conflicts")}
                  className="tw-cockpit-tab"
                >
                  <Icon name="warning" size={12} className="shrink-0" />
                  <span>{t("task-workspace.tab_conflicts")}</span>
                  {writeConflicts.length > 0 && (
                    <span className="tw-tab-badge" data-tone="orange" data-testid="tw-tab-conflicts-count">
                      {writeConflicts.length}
                    </span>
                  )}
                </button>
                <button
                  type="button"
                  role="tab"
                  aria-selected={cockpitView === "mergetrain"}
                  data-testid="tw-tab-mergetrain"
                  onClick={() => setCockpitView("mergetrain")}
                  className="tw-cockpit-tab"
                >
                  <Icon name="merge" size={12} className="shrink-0" />
                  <span>{t("task-workspace.tab_mergetrain")}</span>
                </button>
                {canWrite && (
                  <button
                    type="button"
                    role="tab"
                    aria-selected={cockpitView === "maintenance"}
                    data-testid="tw-tab-maintenance"
                    onClick={() => setCockpitView("maintenance")}
                    className="tw-cockpit-tab"
                  >
                    <Icon name="sliders" size={12} className="shrink-0" />
                    <span>{t("task-workspace.tab_maintenance")}</span>
                  </button>
                )}
              </nav>
            )}

            {!unavailable && cockpitView === "board" && (
              <div className="tw-filters" role="region" aria-label={t("task-workspace.title")}>
                <select
                  aria-label={t("task-workspace.filter_direction")}
                  data-testid="tw-filter-direction"
                  value={directionFilter}
                  onChange={(e) => setDirectionFilter(e.target.value)}
                  className="tw-select"
                >
                  <option value="">{t("task-workspace.filter_direction_all")}</option>
                  {directionOptions.map((opt) => (
                    <option key={opt.id} value={opt.id}>
                      {opt.count !== undefined ? `${opt.label} (${opt.count})` : opt.label}
                    </option>
                  ))}
                </select>

                <select
                  aria-label={t("task-workspace.filter_repository")}
                  data-testid="tw-filter-repository"
                  value={repositoryFilter}
                  onChange={(e) => setRepositoryFilter(e.target.value)}
                  className="tw-select"
                >
                  <option value="">{t("task-workspace.filter_repository_all")}</option>
                  {repositoryOptions.map((opt) => (
                    <option key={opt.id} value={opt.id}>
                      {opt.count !== undefined ? `${opt.label} (${opt.count})` : opt.label}
                    </option>
                  ))}
                </select>

                <button
                  type="button"
                  aria-pressed={staleOnly}
                  data-testid="tw-filter-stale"
                  onClick={() => setStaleOnly((v) => !v)}
                  className="tw-stale-pill"
                >
                  <Icon name="clock" size={13} />
                  <span>{t("task-workspace.filter_stale")}</span>
                </button>

                {staleOnly && (
                  <label className="flex items-center gap-1.5 text-submeta text-ink-2">
                    <input
                      type="number"
                      min="1"
                      step="any"
                      inputMode="decimal"
                      aria-label={t("task-workspace.filter_stale_hours_label")}
                      aria-invalid={staleHoursInvalid || undefined}
                      data-testid="tw-stale-hours"
                      value={staleHoursDraft}
                      onChange={(e) => handleStaleHoursChange(e.target.value)}
                      className="tw-hours-input"
                    />
                    <span>{t("task-workspace.filter_stale_hours")}</span>
                  </label>
                )}

                {hasActiveFilters && (
                  <Button tone="quiet" size="sm" testId="tw-filter-reset" onClick={handleResetFilters}>
                    {t("task-workspace.filter_reset")}
                  </Button>
                )}
              </div>
            )}

            {cockpitView === "board" && staleOnly && staleHoursInvalid && (
              <p role="alert" className="border-b border-line bg-inset px-4 py-1.5 text-submeta text-red">
                {t("task-workspace.filter_stale_invalid")}
              </p>
            )}

            <div className="tw-scroll">
              {!unavailable && cockpitView === "decisions" ? (
                <WorkspaceDecisionsPanel
                  manager={manager}
                  owner={owner}
                  canWrite={canWrite}
                  refreshTick={refreshTick + localRefresh}
                  resolveTitle={resolveBoardTaskTitle}
                  onSelectTask={onSelectTask}
                  onMutated={handleRefresh}
                  onCountChange={setLiveDecisionCount}
                />
              ) : !unavailable && cockpitView === "conflicts" ? (
                <WorkspaceConflictsPanel
                  manager={manager}
                  owner={owner}
                  conflicts={writeConflicts}
                  loading={conflictsLoading}
                  error={conflictsError}
                  resolveTitle={resolveBoardTaskTitle}
                  onSelectTask={onSelectTask}
                  onRefresh={() => setConflictsReload((n) => n + 1)}
                />
              ) : !unavailable && cockpitView === "mergetrain" ? (
                <WorkspaceMergeTrainPanel
                  manager={manager}
                  owner={owner}
                  refreshTick={refreshTick + localRefresh}
                  resolveTitle={resolveBoardTaskTitle}
                  onSelectTask={onSelectTask}
                />
              ) : !unavailable && cockpitView === "maintenance" ? (
                <WorkspaceMaintenancePanel
                  manager={manager}
                  owner={owner}
                  canWrite={canWrite}
                  taskOptions={workspaceTaskOptions}
                  directionOptions={directionOptions}
                  onSelectTask={onSelectTask}
                  onMutated={handleRefresh}
                />
              ) : isColdLoading ? (
                <div className="flex h-48 items-center justify-center" data-testid="tw-loading">
                  <Loading />
                </div>
              ) : unavailable ? (
                <div className="flex flex-col items-center gap-3 px-6 py-12 text-center" data-testid="tw-unavailable">
                  <Icon name="layers" size={24} className="text-ink-3" />
                  <h2 className="text-card-title font-semibold text-ink">{t("task-workspace.unavailable_title")}</h2>
                  <p className="max-w-xs text-meta text-ink-2">{t("task-workspace.unavailable_body")}</p>
                  <div className="flex flex-wrap items-center justify-center gap-2">
                    <Button tone="primary" size="sm" onClick={onSwitchToBasic}>
                      {t("task-workspace.switch_to_basic")}
                    </Button>
                    <Button tone="secondary" size="sm" icon="retry" onClick={handleRefresh}>
                      {t("task-workspace.retry")}
                    </Button>
                  </div>
                </div>
              ) : activeError && !board ? (
                <div className="flex flex-col items-center gap-3 px-6 py-12 text-center" role="alert" data-testid="tw-error">
                  <Icon name="alertCircle" size={24} className="text-orange" />
                  <h2 className="text-card-title font-semibold text-ink">
                    {offline ? t("task-workspace.offline_title") : t("task-workspace.load_error_title")}
                  </h2>
                  <p className="max-w-xs text-meta text-ink-2">
                    {offline ? t("task-workspace.offline_body") : errorText(activeError)}
                  </p>
                  <div className="flex flex-wrap items-center justify-center gap-2">
                    <Button tone="secondary" size="sm" icon="retry" onClick={handleRefresh}>
                      {t("task-workspace.retry")}
                    </Button>
                    <Button tone="quiet" size="sm" onClick={onSwitchToBasic}>
                      {t("task-workspace.switch_to_basic")}
                    </Button>
                  </div>
                </div>
              ) : visibleBuckets.length === 0 ? (
                <div className="flex flex-col items-center gap-2.5 px-6 py-12 text-center" data-testid="tw-empty">
                  <Icon name="layers" size={22} className="text-ink-3" />
                  <p className="text-sm font-medium text-ink">
                    {hasActiveFilters ? t("task-workspace.empty_filtered_title") : t("task-workspace.empty_title")}
                  </p>
                  <p className="max-w-xs text-tree-row text-ink-3">
                    {hasActiveFilters ? t("task-workspace.empty_filtered_body") : t("task-workspace.empty_body")}
                  </p>
                  {hasActiveFilters ? (
                    <Button tone="secondary" size="sm" onClick={handleResetFilters}>
                      {t("task-workspace.filter_reset")}
                    </Button>
                  ) : canWrite && onNewTask ? (
                    <Button tone="primary" size="sm" icon="plus" onClick={onNewTask}>
                      {t("task-workspace.new_task")}
                    </Button>
                  ) : null}
                </div>
              ) : (
                <div className="flex flex-col gap-3" data-testid="tw-buckets">
                  {writeConflicts.length > 0 && (
                    <button
                      type="button"
                      className="tw-conflict-strip"
                      data-testid="tw-board-conflict-banner"
                      onClick={() => setCockpitView("conflicts")}
                    >
                      <span className="flex min-w-0 items-center gap-1.5">
                        <Icon name="warning" size={13} className="shrink-0 text-orange" />
                        <span className="truncate font-medium">
                          {t("task-workspace.conflicts_banner_text", { count: writeConflicts.length })}
                        </span>
                      </span>
                      <span className="shrink-0 font-medium text-accent-ink">
                        {t("task-workspace.conflicts_banner_action")}
                      </span>
                    </button>
                  )}

                  {Boolean(activeError) && (
                    <div
                      className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-line bg-inset px-3 py-2 text-submeta text-ink-2"
                      role="status"
                    >
                      <span className="min-w-0 flex-1">
                        {offline ? t("task-workspace.offline_body") : errorText(activeError)}
                      </span>
                      <Button tone="quiet" size="sm" icon="retry" onClick={handleRefresh}>
                        {t("task-workspace.retry")}
                      </Button>
                    </div>
                  )}

                  {visibleBuckets.map((group) => {
                    const key = group.key;
                    const label = bucketLabel(key);
                    const tone = bucketTone(key);
                    const isClosed = CLOSED_BUCKETS.has(key);
                    const isCollapsed = collapsed[key] ?? isClosed;

                    return (
                      <section
                        key={key}
                        className="tw-bucket"
                        data-tw-bucket={key}
                        data-tone={tone}
                        aria-label={label}
                      >
                        <button
                          type="button"
                          className="tw-bucket-header"
                          aria-expanded={!isCollapsed}
                          aria-label={t("task-workspace.bucket_toggle", { bucket: label, count: group.total_count })}
                          onClick={() => toggleBucket(key)}
                        >
                          <span className="flex min-w-0 items-center gap-2">
                            <span className="tw-bucket-dot" data-tone={tone} aria-hidden="true" />
                            <span className="truncate text-card-title font-semibold text-ink">{label}</span>
                            <span className="text-submeta font-medium text-ink-3 tabular-nums">
                              {group.total_count}
                            </span>
                          </span>
                          <Icon
                            name={isCollapsed ? "chevronRight" : "chevron"}
                            size={14}
                            className="shrink-0 text-ink-3"
                          />
                        </button>

                        {!isCollapsed && (
                          <div role="list">
                            {group.entries.map((entry) => renderEntryCard(entry))}
                          </div>
                        )}
                      </section>
                    );
                  })}
                </div>
              )}
            </div>
          </section>
        )}

        {showDetailPane && detailPane}
      </div>
    </div>
  );
}
