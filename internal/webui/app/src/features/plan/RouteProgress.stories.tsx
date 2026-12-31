import type { Meta, StoryObj } from "@storybook/react-vite";
import { RouteProgressBar } from "./RouteProgress";

const meta = {
  title: "Features/Planner/Route progress",
  component: RouteProgressBar,
  tags: ["autodocs"],
  args: { profile: "gravel", progress: { phase: "updating" } },
  decorators: [
    // The bar is absolutely positioned over the map; this stands in for it.
    (Story) => (
      <div className="relative h-72 w-[28rem] overflow-hidden rounded-2xl bg-[color-mix(in_oklab,var(--ink-2)_10%,var(--panel))]">
        <Story />
      </div>
    ),
  ],
} satisfies Meta<typeof RouteProgressBar>;

export default meta;
type Story = StoryObj<typeof meta>;

export const Calculating: Story = {};

export const Changed: Story = {
  args: {
    progress: {
      phase: "updated",
      change: { first: false, same: false, metres: -1_200, ascentMetres: 40 },
    },
  },
};

export const SameAsBefore: Story = {
  args: {
    progress: {
      phase: "updated",
      change: { first: false, same: true, metres: 0, ascentMetres: 0 },
    },
  },
};
