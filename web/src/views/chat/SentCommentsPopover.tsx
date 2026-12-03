// A sent bubble's comments in full, loaded on demand: the popover of its "N comments" chip (CommentCard.tsx
// SentCommentsChip). Each comment as the bubble used to show it (CommentBlock): its number and where, the words or the
// code, the note, and its jump back to the commented spot.
import { useEffect, useLayoutEffect, useState, type RefObject } from "react";
import { createPortal } from "react-dom";
import { t } from "../../i18n";
import { EASE } from "../../ui/atoms";
import { placeBeside } from "../../ui/place-beside";
import { useHoverPopover } from "../../ui/useHoverPopover";
import { CommentBlock, SentCommentsChipFace, type SentComment } from "./CommentCard";

type Place = ReturnType<typeof placeBeside>;

export function SentCommentsPopover({ comments, chipRef, popRef, autoFocus, onClose, onPointerEnter, onPointerLeave }: {
  comments: readonly SentComment[];
  chipRef: RefObject<HTMLButtonElement | null>;
  popRef: RefObject<HTMLDivElement | null>;
  /** Opened from the keyboard: the first jump (or the card) takes the focus. */
  autoFocus?: boolean;
  onClose: () => void;
  onPointerEnter: (e: React.PointerEvent) => void;
  onPointerLeave: (e: React.PointerEvent) => void;
}) {
  const [place, setPlace] = useState<Place | null>(null);

  useLayoutEffect(() => {
    const update = () => {
      // the chip leads its bubble, which hugs the right: the card starts under it and keeps inside the window
      if (chipRef.current) setPlace(placeBeside(chipRef.current.getBoundingClientRect(), 380));
    };
    update();
    window.addEventListener("resize", update);
    window.addEventListener("scroll", update, true);
    return () => {
      window.removeEventListener("resize", update);
      window.removeEventListener("scroll", update, true);
    };
  }, [chipRef, comments.length]);
  useEffect(() => {
    if (autoFocus) (popRef.current?.querySelector<HTMLElement>("button") ?? popRef.current)?.focus({ preventScroll: true });
  }, [autoFocus, popRef]);

  return createPortal(
    <div
      ref={popRef}
      role="dialog"
      aria-label={t("chat-comments.list_label")}
      data-sent-comments-popover
      tabIndex={-1}
      onPointerEnter={onPointerEnter}
      onPointerLeave={onPointerLeave}
      className="fixed z-40 flex flex-col gap-1.5 overflow-y-auto overscroll-contain rounded-[12px] border border-line-strong bg-surface p-1.5 text-left text-ink shadow-overlay"
      style={{
        width: "min(380px, calc(100vw - 16px))",
        left: place?.left ?? 8,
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

/** The sent comments' chip with its hover and pin (CommentCard.tsx SentCommentsChip draws its face until this is in). */
export function SentCommentsChipLive({ comments }: { comments: readonly SentComment[] }) {
  const pop = useHoverPopover();
  return (
    <>
      <SentCommentsChipFace ref={pop.anchorRef} data-sent-comments-live="" count={comments.length} open={Boolean(pop.open)}
        onPointerEnter={pop.enter} onPointerLeave={pop.leave} onClick={pop.toggle} />
      {pop.open && (
        <SentCommentsPopover comments={comments} chipRef={pop.anchorRef} popRef={pop.popRef} autoFocus={pop.byKeyboard}
          onClose={pop.close} onPointerEnter={pop.enter} onPointerLeave={pop.leave} />
      )}
    </>
  );
}
