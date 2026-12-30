import { useQuery } from "@tanstack/react-query";
import type { ReactNode } from "react";
import { useLayoutEffect } from "react";
import { Navigate, Route, Routes, useLocation, useParams, useSearchParams } from "react-router";
import { webUIConfigQuery } from "./api/queries";
import { Unavailable } from "./components/Unavailable";
import { AccountPage } from "./features/account/AccountPage";
import { ActivitiesPage } from "./features/activity/ActivitiesPage";
import { ActivityPage } from "./features/activity/ActivityPage";
import { AdminPage } from "./features/admin/AdminPage";
import { SignInPage } from "./features/auth/SignInPage";
import { FitnessPage } from "./features/fitness/FitnessPage";
import { PlanPage } from "./features/plan/PlanPage";
import { AtlasPage } from "./features/routes/AtlasPage";
import { RoutesPage } from "./features/routes/RoutesPage";
import { SearchPalette } from "./features/search/SearchPalette";
import { useLanding, useRides } from "./lib/features";
import { useAdmin } from "./lib/identity";
import { parseRouteKey, routePath } from "./lib/library";
import { SearchPaletteProvider } from "./lib/searchPalette";
import { type ThemeChoice, useThemeChoice } from "./lib/theme";

/**
 * Guards an admin-only route. Nothing is rendered while identity is still
 * loading — deciding early would bounce an admin to `/account` on first
 * paint, before their own config has even arrived.
 */
function AdminOnly({ children }: { children: ReactNode }) {
  const { isPending } = useQuery(webUIConfigQuery());
  const admin = useAdmin();

  if (isPending) {
    return null;
  }
  if (admin) {
    return children;
  }

  return <Navigate to="/account" replace />;
}

/** The planner exists only where an admin and a routing engine do. */
function PlanningOnly({ children }: { children: ReactNode }) {
  const { data, isPending } = useQuery(webUIConfigQuery());

  if (isPending) {
    return null;
  }
  if (data?.planning && data.identity.admin) {
    return children;
  }
  if (data?.identity.admin) {
    return (
      <Unavailable
        title="The planner is switched off"
        detail="Either it is switched off under Admin, Service, Features, or no BRouter engine is configured as planning.brouter_url."
      />
    );
  }

  return <Navigate to="/" replace />;
}

/** The rider's own rides and what is worked out from them, sent home while switched off. */
function RidesOnly({ children }: { children: ReactNode }) {
  const rides = useRides();

  if (rides === undefined) {
    return null;
  }

  return rides ? children : <Navigate to="/" replace />;
}

/**
 * The entry address: the landing page, unless it is a `/?route=` link from
 * before a route had a page of its own, which lands on that route's page.
 */
function Home() {
  const [params] = useSearchParams();
  const opened = parseRouteKey(params.get("route"));
  const landing = useLanding();
  const rides = useRides();

  if (opened) {
    return <Navigate to={routePath(opened)} replace />;
  }

  return rides === undefined ? null : <Navigate to={landing} replace />;
}

/**
 * The address a route had before a second provider gave every route a
 * provider of its own. Only VeloPlanner ever handed out a two-segment link, the
 * same assumption the Go handler makes for the same paths.
 */
function OpenedLegacyRoute() {
  const { sourceRouteId, stageOrder } = useParams();

  return <Navigate to={`/routes/veloplanner/${sourceRouteId}/${stageOrder}`} replace />;
}

/**
 * The palette on every page but sign-in: it asks for the config, and a request
 * made without a session is sent to sign in, which would reload that page forever.
 */
function SignedInSearch({ themeChoice }: { themeChoice: ThemeChoice }) {
  const { pathname } = useLocation();

  return pathname.startsWith("/auth/") ? null : <SearchPalette themeChoice={themeChoice} />;
}

/** Each address is a distinct draft, so an opened plan never leaks into the next one. */
function OpenedPlan() {
  const { planId } = useParams();

  return <PlanPage key={planId ?? "new"} />;
}

/**
 * The client routes. These mirror the paths the Go handler serves the entry
 * document for, so a deep link and an in-app navigation resolve identically.
 *
 * The theme choice is read here rather than in `AtlasPage`, even though the
 * control for it is in the bar: the palette it switches is `index.css`'s own,
 * read by every page, and `data-theme` is a document-level attribute — there is
 * exactly one of it, whichever page happens to be mounted.
 */
export function App() {
  const [themeChoice] = useThemeChoice();

  // Layout rather than passive: this app renders nothing until React mounts,
  // so the commit this runs after is the first paint there is — an ordinary
  // effect would let the browser paint the system default first and flash to
  // a remembered override a frame later.
  useLayoutEffect(() => {
    if (themeChoice === "system") {
      document.documentElement.removeAttribute("data-theme");
    } else {
      document.documentElement.dataset.theme = themeChoice;
    }
  }, [themeChoice]);

  return (
    <SearchPaletteProvider>
      <SignedInSearch themeChoice={themeChoice} />
      <Routes>
        <Route path="/" element={<Home />} />
        <Route path="routes" element={<RoutesPage />} />
        <Route
          path="routes/:provider/:sourceRouteId/:stageOrder"
          element={<AtlasPage themeChoice={themeChoice} />}
        />
        <Route path="routes/:sourceRouteId/:stageOrder" element={<OpenedLegacyRoute />} />
        {/* The one page reached without a session. The service serves this same
          document there, so the sign-in form is the application's own. */}
        <Route path="auth/login" element={<SignInPage />} />
        <Route
          path="fitness"
          element={
            <RidesOnly>
              <FitnessPage />
            </RidesOnly>
          }
        />
        {/* One element for both views, so the range and ground chosen survive a switch. */}
        <Route
          path="activities"
          element={
            <RidesOnly>
              <ActivitiesPage />
            </RidesOnly>
          }
        >
          <Route index />
          <Route path="rides" />
        </Route>
        <Route
          path="activities/:activityId"
          element={
            <RidesOnly>
              <ActivityPage />
            </RidesOnly>
          }
        />
        <Route path="account" element={<AccountPage />} />
        <Route path="account/:section" element={<AccountPage />} />
        <Route
          path="plan"
          element={
            <PlanningOnly>
              <OpenedPlan />
            </PlanningOnly>
          }
        />
        <Route
          path="plan/:planId"
          element={
            <PlanningOnly>
              <OpenedPlan />
            </PlanningOnly>
          }
        />
        <Route
          path="admin"
          element={
            <AdminOnly>
              <AdminPage />
            </AdminOnly>
          }
        />
        <Route
          path="admin/:section"
          element={
            <AdminOnly>
              <AdminPage />
            </AdminOnly>
          }
        />
        <Route path="*" element={<Navigate to="/" replace />} />
      </Routes>
    </SearchPaletteProvider>
  );
}
