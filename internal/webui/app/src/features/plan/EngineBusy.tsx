import { IconRefresh } from "@tabler/icons-react";
import { Button } from "../../components/Button";
import { Spinner } from "../../components/ui/spinner";
import { RETRY_WAITS_MS } from "./planner";

/** `retry` is the repeat being waited for or asked, one-based; null once none is left. */
export interface EngineBusyState {
  retry: number | null;
}

/** A preview the routing engine was too busy for: being asked again, or left to the admin. */
export function EngineBusy({ retry, onRetry }: EngineBusyState & { onRetry: () => void }) {
  return (
    <div className="-translate-x-1/2 absolute top-16 left-1/2 z-30 flex items-center gap-2 rounded-full bg-[var(--panel)] py-1.5 pr-1.5 pl-3 shadow-[var(--shadow)] max-md:top-auto max-md:bottom-20 sideways:top-auto sideways:bottom-[calc(0.75rem+env(safe-area-inset-bottom))]">
      {retry === null ? null : (
        <span aria-hidden="true" className="contents">
          <Spinner className="size-3.5 text-[var(--hold)]" />
        </span>
      )}
      <p role="status" className="whitespace-nowrap py-1.5 pr-1.5 text-xs tabular-nums">
        <span className="font-medium text-[var(--hold)]">Routing engine busy</span>
        <span className="text-[var(--ink-2)]">
          {retry === null
            ? " · route not updated"
            : ` · retry ${retry} of ${RETRY_WAITS_MS.length}`}
        </span>
      </p>
      {retry === null ? (
        <Button variant="warning" icon={<IconRefresh />} onClick={onRetry} className="rounded-full">
          Try again
        </Button>
      ) : null}
    </div>
  );
}
