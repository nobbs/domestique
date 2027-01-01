import type { Meta, StoryObj } from "@storybook/react-vite";
import { type RideSeriesKey, SeriesChips, type SeriesState } from "./RideSeries";

/** Every series off, which is where a ride page opens. */
const OFF: Record<RideSeriesKey, SeriesState> = {
  heartRate: "off",
  cadence: "off",
  speed: "off",
  temperature: "off",
  power: "off",
  targetPower: "off",
  estimatedPower: "off",
  aheadOfPrediction: "off",
};

/** What a ride with every outdoor sensor and a matched route holds. */
const OFFERED: RideSeriesKey[] = [
  "heartRate",
  "cadence",
  "speed",
  "temperature",
  "power",
  "aheadOfPrediction",
];

const meta = {
  title: "Features/Activity/Series Chips",
  component: SeriesChips,
  tags: ["autodocs"],
  args: { offered: OFFERED, states: OFF, drawn: [], activeIndex: null, onToggle: () => {} },
  decorators: [
    (Story) => (
      <div className="max-w-3xl bg-[var(--panel)] p-6">
        <Story />
      </div>
    ),
  ],
} satisfies Meta<typeof SeriesChips>;

export default meta;
type Story = StoryObj<typeof meta>;

/** How a ride page opens: nothing drawn, and nothing fetched to draw it. */
export const Resting: Story = {};

/** A virtual ride, which records less: a series it lacks has no chip. */
export const FewerSeries: Story = {
  args: { offered: ["heartRate", "cadence", "speed", "power"] },
};

/**
 * Two series drawn, a third still arriving, and one the service could not be
 * asked for.
 */
export const Reading: Story = {
  args: {
    states: {
      ...OFF,
      heartRate: "drawn",
      cadence: "drawn",
      speed: "loading",
      power: "unavailable",
    },
    drawn: [
      {
        key: "heartRate",
        label: "Heart rate",
        unit: "bpm",
        colour: "var(--series-heart-rate)",
        values: [148],
      },
      {
        key: "cadence",
        label: "Cadence",
        unit: "rpm",
        colour: "var(--series-cadence)",
        values: [86],
      },
    ],
    activeIndex: 0,
  },
};
