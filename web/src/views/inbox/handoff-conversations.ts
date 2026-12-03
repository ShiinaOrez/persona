import { useEffect, useMemo, useState } from "react";
import { storedConversationPath } from "../../lib/handoff-memory";
import { itemKey, type InboxItem } from "../../lib/inbox";
import { conversationChoices, sessionTargetPath, type ConversationChoice } from "../../lib/inbox-handoff";
import { readItemPage } from "./item-page";

export const hasConversationOverflow = (page?: InboxItem) => (page?.handoff?.more_conversations ?? 0) > 0;

/** Ask the item's manager only when the user opens overflow or a remembered conversation may be there. */
export async function readHandoffConversations(item: InboxItem, page?: InboxItem): Promise<ConversationChoice[]> {
  const detail = page ?? await readItemPage(item);
  return conversationChoices((hasConversationOverflow(detail) ? await readItemPage(item, true) : detail)?.handoff);
}

export function otherConversationChoices(choices: ConversationChoice[], shown: ConversationChoice[]): ConversationChoice[] {
  const shownPaths = new Set(shown.map(sessionTargetPath));
  return choices.filter((c) => !shownPaths.has(sessionTargetPath(c)));
}

/** A remembered destination outside the preview still counts when the item's manager offers it. */
export function useRememberedConversation(item: InboxItem, page: InboxItem | undefined, stored: string | null) {
  const path = storedConversationPath(stored);
  const offers = page?.handoff;
  const offered = useMemo(() => conversationChoices(offers).find((c) => sessionTargetPath(c) === path), [offers, path]);
  const lookup = Boolean(path && !offered && (!page || hasConversationOverflow(page)));
  const [checked, setChecked] = useState<{ key: string; choice?: ConversationChoice }>();
  const key = `${itemKey(item)}\u0000${path ?? ""}`;

  useEffect(() => {
    if (!lookup) return;
    let live = true;
    readHandoffConversations(item, page).then(
      (choices) => { if (live) setChecked({ key, choice: choices.find((c) => sessionTargetPath(c) === path) }); },
      () => { if (live) setChecked({ key }); },
    );
    return () => { live = false; };
    // eslint-disable-next-line react-hooks/exhaustive-deps -- the item is its key, and the lookup follows the detail
  }, [key, lookup, page, path]);

  return { choice: offered ?? (lookup && checked?.key === key ? checked.choice : undefined), checking: lookup && checked?.key !== key };
}
