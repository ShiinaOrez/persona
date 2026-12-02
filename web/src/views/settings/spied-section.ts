// What Settings as one long page is showing (SettingsOverview.tsx): the section being read, its chapters and the
// chapter being read. A store of its own so the sidebar's categories and a section that cares (Labs' read receipt)
// follow the scroll without drawing Settings, and every section in it, again on each change.
import { useSyncExternalStore } from "react";
import type { Tab } from "./nav";

export type SpiedChapter = { id: string; title: string };
export type Spied = {
  /** Null while Settings is not one long page. */
  section: Tab | null;
  /** The section's chapters (SettingsChapter), when it has enough to be worth a list. */
  chapters: readonly SpiedChapter[];
  chapter: string | null;
};

const NONE: Spied = { section: null, chapters: [], chapter: null };
let now: Spied = NONE;
const listeners = new Set<() => void>();

const sameChapters = (a: readonly SpiedChapter[], b: readonly SpiedChapter[]) =>
  a.length === b.length && a.every((c, i) => c.id === b[i].id && c.title === b[i].title);

export function setSpied(next: Partial<Spied> | null) {
  const merged = next ? { ...now, ...next } : NONE;
  if (merged.section === now.section && merged.chapter === now.chapter && sameChapters(merged.chapters, now.chapters)) return;
  now = { ...merged, chapters: sameChapters(merged.chapters, now.chapters) ? now.chapters : merged.chapters };
  for (const f of listeners) f();
}

const subscribe = (f: () => void) => (listeners.add(f), () => void listeners.delete(f));
export const useSpied = (): Spied => useSyncExternalStore(subscribe, () => now, () => NONE);
export const useSpiedSection = (): Tab | null => useSyncExternalStore(subscribe, () => now.section, () => null);
/** The section being read now, for a handler (not a render). */
export const spiedSection = (): Tab | null => now.section;
