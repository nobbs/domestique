import { IconChevronLeft, IconChevronRight } from "@tabler/icons-react";
import { type ComponentProps, type Ref, useState } from "react";
import {
  Drawer,
  DrawerContent,
  DrawerHeader,
  DrawerTitle,
  DrawerTrigger,
} from "@/components/ui/drawer";
import { useNarrowViewport, useSidewaysPhone } from "../lib/mediaQuery";
import { ImpersonationBanner } from "./ImpersonationBanner";
import { MenuBar } from "./MenuBar";

export interface LayoutProps {
  /** The full-bleed library map. */
  map?: React.ReactNode;
  /** Search, filters, results, and route detail. */
  children?: React.ReactNode;
  /**
   * The wide panel along the map's foot, where a route is open.
   *
   * In the overlay workspace it is a sibling of the rail rather than part of
   * it, which is what makes the camera work without any arithmetic here:
   * `useOverlayInsets` measures the overlay's children, and `insetsFrom` gives
   * a wide short panel to the bottom edge it eats least of. In the sidebar
   * workspace it is a strip beneath the map, which shrinks the map's box
   * instead; a page that frames bounds there passes `MapViewport` a
   * `fitRevision` that changes with the strip's height.
   *
   * Below the breakpoint there is no map to stand on — the panels are a Drawer,
   * or a column beside the map on a phone held sideways — so it goes in there
   * with everything else.
   */
  dock?: React.ReactNode;
  /** The compact control that opens the narrow-screen workspace. */
  drawerLabel?: React.ReactNode;
  /** Stretches the control across the foot instead of leaving it a pill in the corner. */
  drawerWide?: boolean;
  /** Whether the narrow-screen workspace is open, for a page that closes it to show its map. */
  drawerOpen?: boolean;
  onDrawerOpenChange?: (open: boolean) => void;
  /** What takes focus when the Drawer closes, where that is not the control that opened it. */
  drawerFinalFocus?: ComponentProps<typeof DrawerContent>["finalFocus"];
  drawerTriggerRef?: Ref<HTMLButtonElement>;
  /** The narrow-screen workspace's accessible name. */
  drawerTitle?: string;
  /** The wide-screen workspace's accessible name. */
  workspaceLabel?: string;
  /** Where the wide-screen workspace stands: a card over the map, or a column beside it. */
  workspace?: "overlay" | "sidebar";
}

/** The map stays mounted while the same workspace becomes a rail or a Drawer. */
export function Layout({
  map,
  children,
  dock,
  drawerLabel = "Browse routes",
  drawerWide = false,
  drawerOpen: givenOpen,
  onDrawerOpenChange,
  drawerFinalFocus,
  drawerTriggerRef,
  drawerTitle = "Route library",
  workspaceLabel = "Route library controls",
  workspace = "overlay",
}: LayoutProps) {
  const [ownOpen, setOwnOpen] = useState(false);
  const drawerOpen = givenOpen ?? ownOpen;
  const setDrawerOpen = (open: boolean) => {
    setOwnOpen(open);
    onDrawerOpenChange?.(open);
  };
  const narrow = useNarrowViewport();
  const sideways = useSidewaysPhone();
  const [columnOpen, setColumnOpen] = useState(true);
  return (
    /*
     * A column, not a stack: the bar takes its own height off the top and the
     * map has what is left. Nothing measures the bar and holds the camera out
     * from under it, because the map's frame no longer reaches it.
     */
    <div className="flex h-dvh flex-col bg-[var(--ground)] text-[var(--ink)]">
      <MenuBar />
      <ImpersonationBanner />
      <main className="relative isolate flex min-h-0 flex-1 overflow-hidden">
        {workspace === "sidebar" && !narrow && !sideways ? (
          <aside
            className="flex w-[24rem] shrink-0 flex-col overflow-y-auto border-[var(--rule)] border-r bg-[var(--panel)]"
            aria-label={workspaceLabel}
          >
            {children}
          </aside>
        ) : null}
        {sideways ? (
          // It reaches under the camera, so what it holds starts clear of that.
          // Folded it is only hidden, and keeps what the reader had chosen in it.
          <aside
            hidden={!columnOpen}
            className="w-[calc(min(21rem,46vw)+env(safe-area-inset-left))] shrink-0 overflow-y-auto overscroll-contain border-[var(--rule)] border-r bg-[var(--base)] pb-[env(safe-area-inset-bottom)] pl-[env(safe-area-inset-left)]"
            aria-label={workspaceLabel}
          >
            <div className={workspace === "sidebar" ? undefined : "p-2"}>
              {children}
              {dock}
            </div>
          </aside>
        ) : null}
        <div
          className={`flex min-w-0 flex-1 flex-col ${sideways && columnOpen ? "[--map-safe-left:0px]" : ""}`}
        >
          <div className="relative min-h-0 flex-1">
            <div className="absolute inset-0">{map}</div>
            {/* One overlay for both layouts: `useOverlayInsets` watches what stands in it. */}
            <div
              className={`shell__overlay pointer-events-none absolute inset-0 ${narrow ? "z-30" : "z-20"}`}
            >
              {sideways ? null : narrow ? (
                <div
                  className={`${drawerWide ? "left-[calc(0.75rem+env(safe-area-inset-left))]" : "max-w-[calc(100%-1.5rem)]"} pointer-events-auto absolute right-[calc(0.75rem+env(safe-area-inset-right))] bottom-[calc(0.75rem+env(safe-area-inset-bottom))]`}
                >
                  <Drawer open={drawerOpen} onOpenChange={setDrawerOpen} showSwipeHandle>
                    <DrawerTrigger
                      ref={drawerTriggerRef}
                      className={`${drawerWide ? "w-full text-left" : "max-w-full"} rounded-lg bg-[var(--panel)] px-3 py-2 text-sm font-semibold shadow-[var(--shadow)]`}
                    >
                      {drawerLabel}
                    </DrawerTrigger>
                    <DrawerContent
                      finalFocus={drawerFinalFocus}
                      className="bg-[var(--panel)] text-[var(--ink)]"
                    >
                      <DrawerHeader className="sr-only">
                        <DrawerTitle>{drawerTitle}</DrawerTitle>
                      </DrawerHeader>
                      <div className="min-h-0 overflow-y-auto p-3 pb-[calc(0.75rem+env(safe-area-inset-bottom))]">
                        {children}
                        {dock}
                      </div>
                    </DrawerContent>
                  </Drawer>
                </div>
              ) : (
                <>
                  {workspace === "sidebar" ? null : (
                    // No card of its own: every panel that stands here brings its
                    // own. A rail with chrome paints an empty rounded square over
                    // the map for as long as the library is still on its way, and
                    // then sheds it as the search pill mounts.
                    //
                    // It scrolls only where something it cannot bound stands in
                    // it: a panel holds its own height, an alert is as long as
                    // the failure it is reporting. Scrolling always would clip
                    // the pill's shadow, which a scroll box cannot show.
                    <aside
                      className="pointer-events-auto absolute top-3 left-3 flex max-h-[calc(100%-1.5rem)] w-fit max-w-[calc(100dvw-1.5rem)] flex-col gap-3 has-[>[data-slot=alert]]:overflow-y-auto"
                      aria-label={workspaceLabel}
                    >
                      {children}
                    </aside>
                  )}
                  {dock === undefined || workspace === "sidebar" ? null : (
                    // The whole width of the foot. The card above it is a fixed
                    // height that clears this by a long way, so there is nothing to
                    // start clear of — and the lanes drawn against distance want
                    // every pixel of width there is, because width is what resolves
                    // them. Centred within it, so a dock that folds to a pill leaves
                    // it in the middle of the ground it had.
                    <div className="pointer-events-auto absolute right-3 bottom-3 left-3 flex justify-center">
                      {dock}
                    </div>
                  )}
                </>
              )}
            </div>
            {sideways ? (
              // Off the overlay, whose every child the camera is held clear of.
              <button
                ref={drawerTriggerRef}
                type="button"
                aria-expanded={columnOpen}
                aria-label={columnOpen ? "Hide the panel" : "Show the panel"}
                onClick={() => setColumnOpen(!columnOpen)}
                className="absolute top-1/2 left-[var(--map-safe-left)] z-20 grid h-14 w-7 -translate-y-1/2 place-items-center rounded-r-xl bg-[var(--panel)] text-[var(--ink-2)] shadow-[var(--shadow)] after:absolute after:-inset-y-2 after:-right-3 after:left-0 hover:text-[var(--ink)] focus-visible:outline-2 focus-visible:outline-[var(--accent)]"
              >
                {columnOpen ? (
                  <IconChevronLeft size={18} stroke={2} aria-hidden="true" />
                ) : (
                  <IconChevronRight size={18} stroke={2} aria-hidden="true" />
                )}
              </button>
            ) : null}
          </div>
          {dock === undefined || workspace !== "sidebar" || narrow || sideways ? null : dock}
        </div>
      </main>
    </div>
  );
}

/** A page that is read rather than looked at. */
export function PageShell({ children }: { children: React.ReactNode }) {
  return (
    <div className="flex min-h-dvh flex-col bg-[var(--base)] text-[var(--ink)]">
      {/* One sticky block, so the banner stays under the bar as the page scrolls. */}
      <div className="sticky top-0 z-40">
        <MenuBar />
        <ImpersonationBanner />
      </div>
      <main className="flex-1 px-4 py-6 sm:px-6 sm:py-8">{children}</main>
    </div>
  );
}
