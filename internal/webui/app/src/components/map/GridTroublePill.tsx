import { IconRefresh } from "@tabler/icons-react";
import { type CSSProperties, type RefObject, useLayoutEffect, useRef } from "react";
import { type Insets, NO_INSETS } from "../../lib/overlayInsets";
import { Button } from "../Button";
import { useGridTrouble } from "./useGridTrouble";

/** Stays pressable-looking and focused through a repeat; hands its focus on when it goes. */
function RetryButton({
  retrying,
  onRetry,
  returnFocus,
}: {
  retrying: boolean;
  onRetry: () => void;
  returnFocus: RefObject<HTMLElement | null>;
}) {
  const holder = useRef<HTMLSpanElement>(null);
  useLayoutEffect(() => {
    const held = holder.current;

    return () => {
      if (held?.contains(document.activeElement)) {
        returnFocus.current?.focus();
      }
    };
  }, [returnFocus]);

  return (
    <span ref={holder} className="contents">
      <Button
        variant="warning"
        icon={<IconRefresh className={retrying ? "motion-safe:animate-spin" : undefined} />}
        // Not `disabled`, which would drop the focus the press just had.
        aria-disabled={retrying}
        onClick={retrying ? undefined : onRetry}
        className="rounded-full aria-disabled:opacity-60"
      >
        Try again
      </Button>
    </span>
  );
}

/** Says over the map that a weather overlay is switched on and has nothing to draw. */
export function GridTroublePill({
  insets = NO_INSETS,
  returnFocus,
}: {
  /** What the panels cover, so the message stands in the map they leave free. */
  insets?: Insets;
  /** Where the keyboard goes when the button it was on does. */
  returnFocus: RefObject<HTMLElement | null>;
}) {
  const { trouble, retry } = useGridTrouble();
  if (trouble === null) {
    return null;
  }
  const place = {
    "--pill-shift": `${(insets.left - insets.right) / 2}px`,
    "--pill-top": `max(4rem, ${insets.top + 12}px)`,
    "--pill-foot": `max(5rem, ${insets.bottom + 12}px)`,
  } as CSSProperties;

  // `font-sans` restated: the map's container sets a font of its own.
  return (
    <div
      style={place}
      className="-translate-x-1/2 pointer-events-auto absolute top-(--pill-top) left-[calc(50%+var(--pill-shift))] z-30 flex items-center gap-2 rounded-full bg-[var(--panel)] px-3 py-1.5 font-sans shadow-[var(--shadow)] has-[button]:pr-1.5 max-md:top-auto max-md:bottom-(--pill-foot) sideways:top-auto sideways:bottom-[calc(0.75rem+env(safe-area-inset-bottom))]"
    >
      <p role="alert" className="whitespace-nowrap py-1.5 font-medium text-[var(--hold)] text-xs">
        {trouble === "offline"
          ? "No connection · weather loads once it is back"
          : "Weather could not be loaded"}
      </p>
      {trouble === "offline" ? null : (
        <RetryButton retrying={trouble === "retrying"} onRetry={retry} returnFocus={returnFocus} />
      )}
    </div>
  );
}
