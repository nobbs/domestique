import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type { ComponentProps } from "react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { useNarrowViewport, useSidewaysPhone } from "../lib/mediaQuery";

vi.mock("../lib/mediaQuery", () => ({
  useNarrowViewport: vi.fn(),
  useSidewaysPhone: vi.fn(() => false),
}));
vi.mock("./MenuBar", () => ({ MenuBar: () => <span>Domestique</span> }));
vi.mock("./ImpersonationBanner", () => ({ ImpersonationBanner: () => null }));

const { Layout } = await import("./Layout");

function show(
  narrow: boolean,
  labels?: Pick<ComponentProps<typeof Layout>, "drawerLabel" | "drawerTitle" | "workspaceLabel">,
) {
  vi.mocked(useNarrowViewport).mockReturnValue(narrow);

  return render(
    <Layout map={<div aria-label="Route map" role="img" />} {...labels}>
      <button type="button">Route control</button>
    </Layout>,
  );
}

beforeEach(() => {
  vi.mocked(useNarrowViewport).mockReset();
  vi.mocked(useSidewaysPhone).mockReset();
});

describe("Layout", () => {
  it("keeps the route workspace in a non-modal rail on wide screens", () => {
    show(false);

    expect(screen.getByRole("complementary", { name: "Route library controls" })).toContainElement(
      screen.getByRole("button", { name: "Route control" }),
    );
    expect(screen.queryByRole("button", { name: "Browse routes" })).toBeNull();
  });

  // The rail used to bring its own card, which painted an empty rounded square
  // over the map until the first panel mounted and then shed it mid-flight.
  it("gives the overlay rail no card of its own", () => {
    show(false);

    const rail = screen.getByRole("complementary", { name: "Route library controls" });

    expect(rail.className).not.toMatch(/bg-|shadow-|\bp-3\b/);
  });

  it("stands a sidebar workspace and its dock beside the map, off the overlay", () => {
    vi.mocked(useNarrowViewport).mockReturnValue(false);
    render(
      <Layout
        map={<div aria-label="Route map" role="img" />}
        workspace="sidebar"
        dock={<output>Dock</output>}
      >
        <button type="button">Route control</button>
      </Layout>,
    );

    const overlay = document.querySelector(".shell__overlay");
    expect(overlay).not.toContainElement(screen.getByRole("button", { name: "Route control" }));
    expect(overlay).not.toContainElement(screen.getByText("Dock"));
    expect(overlay?.children).toHaveLength(0);
    const pane = screen.getByRole("img", { name: "Route map" }).parentElement?.parentElement;
    expect(pane?.nextElementSibling).toBe(screen.getByText("Dock"));
  });

  it.each(["overlay", "sidebar"] as const)(
    "stands a %s workspace in a column a phone on its side can fold",
    async (workspace) => {
      vi.mocked(useNarrowViewport).mockReturnValue(true);
      vi.mocked(useSidewaysPhone).mockReturnValue(true);
      const user = userEvent.setup();
      render(
        <Layout
          map={<div aria-label="Route map" role="img" />}
          workspace={workspace}
          dock={<output>Dock</output>}
        >
          <button type="button">Route control</button>
        </Layout>,
      );

      const column = screen.getByRole("complementary", { name: "Route library controls" });
      expect(column).toContainElement(screen.getByRole("button", { name: "Route control" }));
      expect(column).toContainElement(screen.getByText("Dock"));
      expect(screen.getAllByText("Dock")).toHaveLength(1);
      expect(screen.queryByRole("button", { name: "Browse routes" })).toBeNull();
      // The camera is held clear of the overlay's children.
      expect(document.querySelector(".shell__overlay")?.children).toHaveLength(0);

      await user.click(screen.getByRole("button", { name: "Hide the panel" }));
      expect(screen.queryByText("Dock")).toBeNull();
      const show = screen.getByRole("button", { name: "Show the panel" });
      expect(show).toHaveAttribute("aria-expanded", "false");
      expect(show).toHaveFocus();
      await user.click(show);
      expect(screen.getByText("Dock")).toBeInTheDocument();
    },
  );

  it("lets the page open and close the mobile workspace", () => {
    vi.mocked(useNarrowViewport).mockReturnValue(true);
    const onDrawerOpenChange = vi.fn();
    const page = (open: boolean) => (
      <Layout drawerOpen={open} onDrawerOpenChange={onDrawerOpenChange}>
        <button type="button">Route control</button>
      </Layout>
    );
    const { rerender } = render(page(false));

    screen.getByRole("button", { name: "Browse routes" }).click();
    expect(onDrawerOpenChange).toHaveBeenCalledWith(true);
    expect(screen.queryByRole("button", { name: "Route control" })).toBeNull();

    rerender(page(true));
    expect(screen.getByRole("button", { name: "Route control" })).toBeInTheDocument();
  });

  it("opens the mobile workspace as a dismissible, labelled Drawer", async () => {
    const user = userEvent.setup();
    show(true);
    const trigger = screen.getByRole("button", { name: "Browse routes" });

    await user.click(trigger);

    expect(screen.getByRole("dialog", { name: "Route library" })).toContainElement(
      screen.getByRole("button", { name: "Route control" }),
    );

    await user.keyboard("{Escape}");

    await waitFor(() => expect(screen.queryByRole("dialog", { name: "Route library" })).toBeNull());
    expect(trigger).toHaveFocus();
  });

  it("uses a page's own labels for the narrow workspace", async () => {
    const user = userEvent.setup();
    show(true, {
      drawerLabel: "Plan a route",
      drawerTitle: "Route planner",
      workspaceLabel: "Route planner controls",
    });
    const trigger = screen.getByRole("button", { name: "Plan a route" });

    await user.click(trigger);

    expect(screen.getByRole("dialog", { name: "Route planner" })).toContainElement(
      screen.getByRole("button", { name: "Route control" }),
    );
  });
});
