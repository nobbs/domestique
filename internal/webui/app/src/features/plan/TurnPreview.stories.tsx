import type { Meta, StoryObj } from "@storybook/react-vite";
import type { PlanTurn } from "../../api/types";
import { TurnCard } from "./TurnPreview";

const TURNS: PlanTurn[] = [
  { turn: "left", text: "Left onto Mill Lane", distanceMetres: 420, longitude: 8, latitude: 49 },
  {
    turn: "keep_right",
    text: "Keep right onto Old Coach Road to Upper Exa...",
    distanceMetres: 12_400,
    longitude: 8.1,
    latitude: 49,
  },
  { turn: "u_turn", text: "U-turn", distanceMetres: 12_900, longitude: 8.1, latitude: 49.1 },
];

const meta = {
  title: "Features/Planner/Turn card",
  component: TurnCard,
  decorators: [
    (Story) => (
      <div className="w-[22rem] p-4">
        <Story />
      </div>
    ),
  ],
  args: { turns: TURNS, index: 1, onSelect: () => {}, onClose: () => {} },
} satisfies Meta<typeof TurnCard>;

export default meta;
type Story = StoryObj<typeof meta>;

export const LongStreet: Story = {};

export const First: Story = { args: { index: 0 } };

export const Last: Story = { args: { index: 2 } };
