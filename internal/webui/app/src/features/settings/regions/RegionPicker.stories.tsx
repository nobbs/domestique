/**
 * The regions the service is limited to, and what indexing them costs. The map
 * is a placeholder here: its layers need WebGL and a basemap.
 */

import type { Meta, StoryObj } from "@storybook/react-vite";
import { useState } from "react";
import { expect, userEvent, within } from "storybook/test";
import { StoryProviders } from "../../../storybook/fixtures";
import { ChromeMap } from "../../../storybook/mapMock";
import { CATALOGUE } from "./catalogue.generated";
import { RegionPicker } from "./RegionPicker";

/** Holds the selection, as the settings card does. */
function Picker({ initial }: { initial: string[] }) {
  const [value, setValue] = useState(initial);

  return (
    <div className="max-w-4xl rounded-xl border border-[var(--rule)] bg-[var(--panel)] p-5">
      <RegionPicker value={value} onChange={setValue} />
    </div>
  );
}

const meta = {
  title: "Features/Region picker",
  component: Picker,
  tags: ["autodocs"],
  decorators: [
    (Story) => (
      <StoryProviders>
        <ChromeMap layers={false}>
          <div className="bg-[var(--base)] p-4">
            <Story />
          </div>
        </ChromeMap>
      </StoryProviders>
    ),
  ],
  args: { initial: [] },
} satisfies Meta<typeof Picker>;

export default meta;

type Story = StoryObj<typeof meta>;

/** Nothing chosen, so nothing is limited. */
export const NothingChosen: Story = {};

/** The whole country, and the 4.5 GB that asking for it costs. */
export const TheWholeCountry: Story = { args: { initial: ["europe/germany"] } };

/** Three neighbouring states, which together cost a seventh of the country. */
export const SeveralStates: Story = {
  args: {
    initial: ["europe/germany/hessen", "europe/germany/rheinland-pfalz", "europe/germany/saarland"],
  },
};

/** A region is found by its name, which is not always how its slug is spelled. */
export const FoundByName: Story = {
  play: async ({ canvas }: { canvas: ReturnType<typeof within> }) => {
    await userEvent.type(canvas.getByRole("textbox"), "württemberg");
    await expect(await canvas.findByText("europe/germany/baden-wuerttemberg")).toBeVisible();
  },
};

/** Choosing a region drops whatever it already contains. */
export const ChoosingACountryDropsItsStates: Story = {
  args: { initial: ["europe/germany/bayern"] },
  play: async ({ canvas }: { canvas: ReturnType<typeof within> }) => {
    await userEvent.type(canvas.getByRole("textbox"), "europe/germany");
    await userEvent.click(await canvas.findByText("europe/germany"));
    const chosen = within(canvas.getByRole("list", { name: "Selected regions" }));
    await expect(chosen.getByText("Germany")).toBeVisible();
    await expect(chosen.queryByText("Bayern")).not.toBeInTheDocument();
  },
};

/**
 * Geofabrik states no size for a handful of its regions — a few islands and
 * territories. They stay selectable, and the totals say they are a floor rather
 * than counting what they cannot see as nothing.
 *
 * The region is taken from the catalogue rather than named here, so this keeps
 * testing the behaviour if Geofabrik starts publishing a size for whichever one
 * would otherwise have been hardcoded.
 */
const UNPRICED = CATALOGUE.find((entry) => entry.bytes === null)?.slug ?? "";

export const ARegionWithNoPublishedSize: Story = {
  args: { initial: ["europe/germany/saarland", UNPRICED] },
  play: async ({ canvas }: { canvas: ReturnType<typeof within> }) => {
    await expect(await canvas.findByText(/at least 52 MB downloaded/)).toBeVisible();
    await expect(await canvas.findByText(/no published size/)).toBeVisible();
  },
};

/**
 * A stored slug the catalogue does not know is kept and flagged rather than
 * dropped, so it is the reader who takes it out.
 */
export const AnUnknownRegionIsKeptAndFlagged: Story = {
  args: { initial: ["europe/germany", "europe/germay"] },
  play: async ({ canvas }: { canvas: ReturnType<typeof within> }) => {
    await expect(await canvas.findByText(/not in the catalogue/)).toBeVisible();
  },
};
