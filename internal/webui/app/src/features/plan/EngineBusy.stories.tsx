import type { Meta, StoryObj } from "@storybook/react-vite";
import { EngineBusy } from "./EngineBusy";

const meta = {
  title: "Features/Planner/Engine busy",
  component: EngineBusy,
  tags: ["autodocs"],
  args: { retry: 1, onRetry: () => {} },
  decorators: [
    // The bar is absolutely positioned over the map; this stands in for it.
    (Story) => (
      <div className="relative h-72 w-[28rem] overflow-hidden rounded-2xl bg-[color-mix(in_oklab,var(--ink-2)_10%,var(--panel))]">
        <Story />
      </div>
    ),
  ],
} satisfies Meta<typeof EngineBusy>;

export default meta;
type Story = StoryObj<typeof meta>;

export const Retrying: Story = {};

export const LeftToTheAdmin: Story = { args: { retry: null } };
