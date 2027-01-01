import type { Meta, StoryObj } from "@storybook/react-vite";
import { useQueryClient } from "@tanstack/react-query";
import type { ReactNode } from "react";
import { getGetPlanDeliveryQueryKey } from "../../api/generated";
import type { PlanRoutePreview, PlanTurn } from "../../api/types";
import { StoryProviders } from "../../storybook/fixtures";
import { seedQuery } from "../../test/seedQuery";
import { PlannerSidebar } from "./PlannerSidebar";
import { initialPlannerState, type PlannerWaypoint } from "./planner";

/** Answers the delivery query up front: asked for real, a story's 401 would send the frame to sign-in. */
function NoDeliveries({ children }: { children: ReactNode }) {
  const client = useQueryClient();
  for (const planId of [4, 5]) {
    seedQuery(client, getGetPlanDeliveryQueryKey(planId), { data: { targets: [] } });
  }
  return children;
}

const meta = {
  title: "Features/Planner/Sidebar",
  component: PlannerSidebar,
  decorators: [
    (Story) => (
      <StoryProviders>
        <NoDeliveries>
          <div className="flex h-[640px] w-[24rem] flex-col">
            <Story />
          </div>
        </NoDeliveries>
      </StoryProviders>
    ),
  ],
  args: {
    state: initialPlannerState,
    preview: null,
    planId: null,
    published: false,
    changed: false,
    saving: false,
    saveError: null,
    onSave: () => {},
    dispatch: () => {},
  },
} satisfies Meta<typeof PlannerSidebar>;

export default meta;
type Story = StoryObj<typeof meta>;

function waypoints(count: number, straight: number[] = []): PlannerWaypoint[] {
  return Array.from({ length: count }, (_, id) => ({
    id,
    longitude: 8 + id * 0.02,
    latitude: 49 + (id % 3) * 0.01,
    ...(straight.includes(id) ? { straight: true } : {}),
  }));
}

const turns: PlanTurn[] = [
  { turn: "left", text: "Left onto Mill Lane", distanceMetres: 420 },
  { turn: "straight", text: "Straight on", distanceMetres: 980 },
  { turn: "roundabout", text: "Roundabout exit 2 onto Station Road", distanceMetres: 3_150 },
  { turn: "u_turn", text: "U-turn", distanceMetres: 5_600 },
  {
    turn: "keep_right",
    text: "Keep right onto Old Coach Road to Upper Exa...",
    distanceMetres: 12_400,
  },
].map((turn) => ({ ...turn, longitude: 8, latitude: 49 }) as PlanTurn);

function preview(count: number): PlanRoutePreview {
  return {
    geometry: { type: "LineString", coordinates: [] },
    distanceMetres: count * 4_200,
    ascentMetres: count * 35,
    movingSeconds: count * 720,
    waypointProgress: Array.from({ length: count }, (_, index) => ({
      distanceMetres: index * 4_200,
      movingSeconds: index * 720,
    })),
  };
}

export const NewPlan: Story = {};

export const Draft: Story = {
  args: {
    state: {
      ...initialPlannerState,
      name: "Saturday gravel",
      profile: "gravel",
      cues: true,
      waypoints: waypoints(4, [2]),
      avoid: [{ id: 0, longitude: 8.05, latitude: 49.05, radiusMetres: 250 }],
    },
    preview: preview(4),
    planId: 4,
    changed: true,
    turns,
  },
};

/** The turns in place of the waypoints, one of them shown on the map. */
export const TurnsListed: Story = {
  args: { ...Draft.args, turnsOpen: true, selectedTurn: 2 },
};

export const LongListFolded: Story = {
  args: {
    state: { ...initialPlannerState, name: "Long loop", waypoints: waypoints(15, [6, 11]) },
    preview: preview(15),
    planId: 5,
    published: true,
    focusId: 8,
  },
};

export const SaveFailed: Story = {
  args: {
    ...Draft.args,
    saveError: "The plan changed since it was loaded.",
  },
};

/** The line crosses the border of the enabled regions, so Save is off. */
export const LeavesTheEnabledRegions: Story = {
  args: {
    ...Draft.args,
    outside: {
      message:
        "The route leaves the enabled regions between waypoints 2 and 3. Add or move a waypoint to keep it inside.",
      blocks: "save",
    },
  },
};

/** A running trace owns the plan: every editing control the sidebar offers is disabled. */
export const LockedWhileTracing: Story = {
  args: {
    ...Draft.args,
    locked: true,
  },
};
