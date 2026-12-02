// A sent bubble's comments in full, loaded on demand: the popover of its "N comments" chip (CommentCard.tsx
// SentCommentsChip). Each comment as the bubble used to show it (CommentBlock): its number and where, the words or the
// code, the note, and its jump back to the commented spot.
import { useLayoutEffect, useState, type RefObject } from "react";
import { createPortal } from "react-dom";
import { t } from "../../i18n";
import { EASE } from "../../ui/atoms";
import { CommentBlock, type SentComment } from "./CommentCard";

const MAX_W = 380;
const EDGE = 8;
const GAP = 6;
/** Below the chip while this much room is there, above it otherwise. */
const MIN_BELOW = 200;

type Place = { left: number; top?: number; bottom?: number; maxHeight: number };

export function SentCommentsPopover({ comments, chipRef, popRef, onClose, onPointerEnter, onPointerLeave }: {
  comments: readonly SentComment[];
  chipRef: RefObject<HTMLButtonElement | null>;
  popRef: RefObject<HTMLDivElement | null>;
  onClose: () => void;
  onPointerEnter: (e: React.PointerEvent) => void;
  onPointerLeave: (e: React.PointerEvent) => void;
}) {
  const [place, setPlace] = useState<Place | null>(null);

  useLayoutEffect(() => {
    const update = () => {
      const chip = chipRef.current;
      if (!chip) return;
      const r = chip.getBoundingClientRect();
      const w = Math.min(MAX_W, Math.max(200, window.innerWidth - EDGE * 2));
      // the chip leads its bubble, which hugs the right: the card starts under it and keeps inside the window
      const left = Math.round(Math.min(Math.max(r.left, EDGE), Math.max(EDGE, window.innerWidth - w - EDGE)));
      const below = window.innerHeight - r.bottom - GAP - EDGE;
      const above = r.top - GAP - EDGE;
      setPlace(below >= MIN_BELOW || below >= above
        ? { left, top: Math.round(r.bottom + GAP), maxHeight: Math.round(Math.min(420, below)) }
        : { left, bottom: Math.round(window.innerHeight - r.top + GAP), maxHeight: Math.round(Math.min(420, above)) });
    };
    update();
    window.addEventListener("resize", update);
    window.addEventListener("scroll", update, true);
    return () => {
      window.removeEventListener("resize", update);
      window.removeEventListener("scroll", update, true);
    };
  }, [chipRef, comments.length]);

  return createPortal(
    <div
      ref={popRef}
      role="dialog"
      aria-label={t("chat-comments.list_label")}
      data-sent-comments-popover
      onPointerEnter={onPointerEnter}
      onPointerLeave={onPointerLeave}
      className="fixed z-40 flex w-[min(380px,calc(100vw-16px))] flex-col gap-1.5 overflow-y-auto overscroll-contain rounded-[12px] border border-line-strong bg-surface p-1.5 text-left text-ink shadow-overlay"
      style={{
        left: place?.left ?? EDGE,
        top: place?.top,
        bottom: place?.bottom,
        maxHeight: place?.maxHeight ?? 320,
        visibility: place ? undefined : "hidden",
        animation: `pop-in 140ms ${EASE} both`,
      }}
    >
      {comments.map((c) => (
        <CommentBlock key={c.n} quote={c.quote} n={c.n} open={c.open && (() => { c.open!(); onClose(); })} />
      ))}
    </div>,
    document.body,
  );
}
