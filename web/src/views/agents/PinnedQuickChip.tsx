// The pinned Agents a press away (the owner, 2026-12-02): they are the most used, and their Pinned group sits at the
// list's top, often scrolled out of sight. A chip at the end of the quick filters' line, "Pinned N ⌄" (with the
// attention dot while one of them needs you), opens a menu of them in pin order: each one's state, title and when it
// last moved; choosing one opens its chat. It reads the same pins and sessions as the list, so the complete and the
// paged lists both have it; loaded off the first screen, and nothing pinned draws nothing.
import { useMemo } from "react";
import { t } from "../../i18n";
import { activityOf, sessionTitle, shortTime } from "../../lib/format";
import { agentKey, pinnedSessions } from "../../lib/pins";
import { navigate, useRoute } from "../../lib/router";
import { holdSidebarScroll } from "../../lib/sidebar-api";
import { useAgentSessions } from "../../lib/sessions";
import { useStore } from "../../lib/store";
import { rowKey, useActiveKey } from "../SidebarParts";
import { cx, Menu, useMenu, type MenuItem } from "../../ui/atoms";
import { Icon } from "../../ui/icons";

export default function PinnedQuickChip({ onNavigate }: { onNavigate?: () => void }) {
  const sessions = useAgentSessions();
  const pins = useStore((s) => s.pins);
  const pinned = useMemo(() => (pins ? pinnedSessions(sessions, pins) : []), [sessions, pins]);
  const menu = useMenu();
  // the one on screen is marked, as the list marks its row (a tab's address resolves to its pane, useActiveKey)
  const activeKey = useActiveKey(useRoute());
  if (!pinned.length) return null;
  const label = t("sidebar.pinned_section");
  const needs = pinned.some((s) => activityOf(s) === "needs_you");
  const items: MenuItem[] = pinned.map((s) => ({
    key: agentKey(s),
    label: sessionTitle(s),
    state: activityOf(s),
    hint: s.updated_at ? shortTime(s.updated_at) : undefined,
    current: rowKey(s) === activeKey,
    onSelect: () => {
      // the list stays where the reader left it: no jump up to the Pinned group
      holdSidebarScroll(`s:${agentKey(s)}`);
      navigate({ name: "session", mid: s.machine_id, sid: s.session_id });
      onNavigate?.();
    },
  }));
  return (
    <>
      <button
        type="button"
        data-pinned-quick
        aria-haspopup="menu"
        aria-expanded={Boolean(menu.anchor)}
        aria-label={`${label} ${pinned.length}`}
        title={label}
        onClick={menu.open}
        className={cx(
          "touch-hit relative z-10 ml-auto flex h-6 shrink-0 items-center gap-1 whitespace-nowrap rounded-full px-[7px] text-[11.5px] text-ink-2 transition-colors hover:bg-hover hover:text-ink",
          menu.anchor && "bg-hover",
        )}
      >
        <Icon name="pin" size={11} stroke={2} className="shrink-0" />
        {label}
        <span className="text-ink-3 tabular-nums">{pinned.length}</span>
        {needs && <span aria-hidden data-pinned-quick-needs className="size-1.5 shrink-0 rounded-full bg-attention" />}
        <Icon name="chevron" size={9} stroke={2.4} className="shrink-0" />
      </button>
      {menu.anchor && <Menu anchor={menu.anchor} onClose={menu.close} align="right" width={320} header={label} items={items} />}
    </>
  );
}
