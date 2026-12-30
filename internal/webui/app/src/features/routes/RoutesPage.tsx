/**
 * Routes: the whole library as a list, by name. The landing page where recorded
 * rides are switched off; searching and ranking stay the search palette's.
 */

import { IconRoute } from "@tabler/icons-react";
import { useQuery } from "@tanstack/react-query";
import { useMemo } from "react";
import { Link } from "react-router";
import { routesQuery } from "../../api/queries";
import { routeKey } from "../../api/types";
import { PageShell } from "../../components/Layout";
import { Panel } from "../../components/PanelHeading";
import { Skeleton } from "../../components/ui/skeleton";
import { formatAscent, formatCount, formatDistance, formatMovingTime } from "../../lib/format";
import { matchingRoutes, routePath } from "../../lib/library";
import { providerLabel } from "../../lib/provider";

export function RoutesPage() {
  const { data, isPending, isError } = useQuery(routesQuery());
  const routes = useMemo(() => matchingRoutes(data ?? [], ""), [data]);

  return (
    <PageShell>
      <div className="mx-auto flex w-full max-w-3xl flex-col gap-5">
        <h1 className="font-semibold text-2xl tracking-tight">Routes</h1>
        {isPending ? (
          <Skeleton className="h-64 w-full" role="status" aria-label="Loading routes" />
        ) : isError ? (
          <p className="text-[var(--alert)] text-sm" role="alert">
            Could not load the route library.
          </p>
        ) : routes.length === 0 ? (
          <p className="text-[var(--ink-2)] text-sm">
            The library holds no routes yet. They appear here once a source has been read.
          </p>
        ) : (
          <Panel
            icon={<IconRoute size={18} stroke={1.8} />}
            title="Library"
            subtitle={formatCount(routes.length, "route")}
          >
            <ul className="flex flex-col overflow-hidden rounded-[11px] bg-[color-mix(in_oklab,var(--ink-2)_7%,transparent)]">
              {routes.map((route) => (
                <li
                  key={routeKey(route)}
                  className="border-[var(--panel)] border-b-2 last:border-b-0"
                >
                  <Link
                    to={routePath(route)}
                    className="flex flex-wrap items-baseline justify-between gap-x-4 gap-y-0.5 px-3.5 py-3 text-sm hover:bg-[var(--muted)] focus-visible:outline-2 focus-visible:outline-[var(--accent)] focus-visible:outline-offset-[-2px]"
                  >
                    <span className="min-w-0 truncate font-semibold">{route.title}</span>
                    <span className="text-[var(--ink-2)] text-xs tabular-nums">
                      {formatDistance(route.distanceMetres)} · {formatAscent(route.ascentMetres)} ·{" "}
                      {formatMovingTime(route.movingSeconds)} · {providerLabel(route.provider)}
                    </span>
                  </Link>
                </li>
              ))}
            </ul>
          </Panel>
        )}
      </div>
    </PageShell>
  );
}
