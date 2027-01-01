import { IconRefresh } from "@tabler/icons-react";
import { Button } from "../Button";
import { useGridFailure } from "./useGridFailure";

/** Says over the map that a weather overlay is switched on and has nothing to draw. */
export function GridFailurePill() {
  const { failed, retry } = useGridFailure();
  if (!failed) {
    return null;
  }

  // `font-sans` restated: the map's container sets a font of its own.
  return (
    <div className="-translate-x-1/2 pointer-events-auto absolute top-16 left-1/2 z-30 flex items-center gap-2 rounded-full bg-[var(--panel)] py-1.5 pr-1.5 pl-3 font-sans shadow-[var(--shadow)] max-md:top-auto max-md:bottom-20">
      <p
        role="alert"
        className="whitespace-nowrap py-1.5 pr-1.5 font-medium text-[var(--hold)] text-xs"
      >
        Weather could not be loaded
      </p>
      <Button variant="warning" icon={<IconRefresh />} onClick={retry} className="rounded-full">
        Try again
      </Button>
    </div>
  );
}
