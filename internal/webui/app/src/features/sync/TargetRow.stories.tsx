import type { Meta, StoryObj } from "@storybook/react-vite";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { useState } from "react";
import { expect, fn, screen, userEvent, within } from "storybook/test";
import { webUIConfigQuery } from "../../api/queries";
import type { TargetStatus, WebUIConfig } from "../../api/types";
import { seedQuery } from "../../test/seedQuery";
import { TargetRow } from "./TargetRow";

/** Admin, so the deletion stories below can reach the control they exercise. */
const config: WebUIConfig = {
  basemaps: [],
  sourceBaseUrls: {},
  timezone: "Europe/Berlin",
  identity: { display: "admin@example.test", admin: true },
};

const connected: TargetStatus = {
  id: "rider-a",
  authorisation: "authorized",
  convergence: "current",
  routes: { current: 4, pending: 0, withheld: 0 },
  lastRun: { completedAt: "2026-08-18T06:00:00Z", result: "succeeded" },
};

/**
 * Holds the delete-confirmation state, as `TargetConvergenceCard` does — one
 * slot shared across every row, so only one row's dialog can be open. The
 * popover it opens renders through a portal into `document.body`, outside
 * this story's own canvas root, which is why the interactive stories below
 * read it back with `screen` rather than `canvas`.
 */
function Held({
  target = connected,
  reconciling = false,
  onReconcile = fn(),
}: {
  target?: TargetStatus;
  reconciling?: boolean;
  onReconcile?: () => void;
}) {
  const [open, setOpen] = useState(false);
  const [confirmation, setConfirmation] = useState("");

  return (
    <TargetRow
      target={target}
      reconciling={reconciling}
      onReconcile={onReconcile}
      clear={{
        open,
        onOpenChange: (next) => {
          setOpen(next);
          if (!next) {
            setConfirmation("");
          }
        },
        confirmation,
        onConfirmationChange: setConfirmation,
        pending: false,
        onConfirm: fn(),
      }}
    />
  );
}

const meta = {
  title: "Features/Sync/Target Row",
  component: TargetRow,
  tags: ["autodocs"],
  args: {
    target: connected,
    reconciling: false,
    onReconcile: fn(),
    clear: {
      open: false,
      onOpenChange: fn(),
      confirmation: "",
      onConfirmationChange: fn(),
      pending: false,
      onConfirm: fn(),
    },
  },
  decorators: [
    (Story, { parameters }) => {
      const client = new QueryClient({
        defaultOptions: {
          queries: { enabled: false, retry: false, staleTime: Number.POSITIVE_INFINITY },
        },
      });
      seedQuery(client, webUIConfigQuery().queryKey, config);

      return (
        <QueryClientProvider client={client}>
          <ul className={`${parameters.phone ? "w-80" : "w-[28rem]"} bg-[var(--panel)] p-2`}>
            <Story />
          </ul>
        </QueryClientProvider>
      );
    },
  ],
} satisfies Meta<typeof TargetRow>;

export default meta;
type Story = StoryObj<typeof meta>;

export const Connected: Story = { render: () => <Held /> };

export const Own: Story = {
  render: () => (
    <Held target={{ ...connected, owner: "rider-a", own: true, ownerNickname: "Ry" }} />
  ),
};

/** Owner is admin-only on the wire: only an admin's view names whose target this is. */
export const OwnedByAnotherRider: Story = {
  render: () => <Held target={{ ...connected, owner: "rider-a", ownerNickname: "Bee" }} />,
};

/** A rider whose sign-ins never carried a nickname is told apart by id. */
export const OwnedByAnUnnamedRider: Story = {
  render: () => <Held target={{ ...connected, owner: "rider-a" }} />,
};

const longNamed: TargetStatus = {
  ...connected,
  id: "google-oauth2|100000000000000000001",
  owner: "google-oauth2|100000000000000000001",
  own: true,
  ownerNickname: "Robin-Longname",
};

/** Name, tag and id each end before the actions begin, and none is cut short. */
async function expectNothingCovered(canvasElement: HTMLElement, action: HTMLElement) {
  for (const text of [longNamed.ownerNickname, "You", longNamed.id]) {
    const element = within(canvasElement).getByText(String(text));
    const range = document.createRange();
    range.selectNodeContents(element);
    await expect(range.getBoundingClientRect().right).toBeLessThanOrEqual(
      action.getBoundingClientRect().left,
    );
    await expect(element.scrollWidth).toBeLessThanOrEqual(element.clientWidth || Infinity);
  }
}

/** The width a 375 px phone leaves the row. */
export const OnAPhone: Story = {
  parameters: { phone: true },
  render: () => <Held target={longNamed} />,
  play: async ({ canvas, canvasElement }) => {
    await expectNothingCovered(canvasElement, canvas.getByRole("button", { name: /^Reconcile/ }));
  },
};

export const ReconnectOnAPhone: Story = {
  parameters: { phone: true },
  render: () => <Held target={{ ...longNamed, authorisation: "needs_reauthorization" }} />,
  play: async ({ canvas, canvasElement }) => {
    await expectNothingCovered(
      canvasElement,
      canvas.getByRole("link", { name: "Reconnect your Wahoo account" }),
    );
  },
};

export const Behind: Story = {
  render: () => (
    <Held
      target={{
        ...connected,
        convergence: "lagging",
        routes: { current: 2, pending: 2, withheld: 0 },
      }}
    />
  ),
};

/** A library kept off Wahoo is owed to nobody, so the target is in sync without it. */
export const LibraryKeptOffWahoo: Story = {
  render: () => <Held target={{ ...connected, routes: { current: 4, pending: 0, withheld: 3 } }} />,
};

export const NotConnected: Story = {
  render: () => (
    <Held
      target={{
        id: "rider-b",
        authorisation: "not_authorized",
        convergence: "unauthorized",
        routes: { current: 0, pending: 4, withheld: 0 },
      }}
    />
  ),
};

export const LastWriteFailed: Story = {
  render: () => (
    <Held
      target={{
        ...connected,
        lastRun: { completedAt: "2026-08-18T06:00:00Z", result: "failed", failure: "destination" },
      }}
    />
  ),
};

export const ReconcileReportsItself: Story = {
  args: { onReconcile: fn() },
  play: async ({ canvas, args }) => {
    await userEvent.click(canvas.getByRole("button", { name: "Reconcile now: rider-a" }));

    await expect(args.onReconcile).toHaveBeenCalled();
  },
};

/** The confirmation asks for the target's own id, and disables until it matches. */
export const DeletionNeedsTheTargetId: Story = {
  render: () => <Held />,
  play: async ({ canvas }) => {
    await userEvent.click(canvas.getByRole("button", { name: "Delete all routes…" }));

    const confirm = screen.getByRole("button", {
      name: "Delete every Domestique route from rider-a",
    });
    await expect(confirm).toBeDisabled();

    await userEvent.type(screen.getByRole("textbox"), "rider-a");

    await expect(confirm).not.toBeDisabled();
  },
};
