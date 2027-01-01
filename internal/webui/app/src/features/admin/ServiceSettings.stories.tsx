import type { Meta, StoryObj } from "@storybook/react-vite";
import { expect, userEvent, waitFor, within } from "storybook/test";
import { StoryProviders, StubbedFetch, settings } from "../../storybook/fixtures";
import { ChromeMap } from "../../storybook/mapMock";
import { ServiceSettings } from "./ServiceSettings";

const meta = {
  title: "Features/Service settings",
  component: ServiceSettings,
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
} satisfies Meta<typeof ServiceSettings>;

export default meta;
type Story = StoryObj<typeof meta>;

/** Every field carries what the service answered, in the unit it is set in. */
export const WhatTheServiceIsSetTo: Story = {
  play: async ({ canvas }) => {
    await expect(canvas.getByLabelText("Call the library stale after (hours)")).toHaveValue(26);
    // The regions are chips now rather than typed lines, so what is asserted is
    // that the stored region is held, not that a box contains its text.
    await expect(canvas.getByRole("list", { name: "Selected regions" })).toHaveTextContent(
      "Germany",
    );
  },
};

/**
 * The switch that lets a run delete a whole library asks first, and says that
 * it stays on until it is turned off again.
 */
export const AsksBeforeAnEmptyLibraryMayDelete: Story = {
  play: async ({ canvas }) => {
    const control = canvas.getByRole("switch", {
      name: "Let an empty library delete a target's routes",
    });
    await expect(control).not.toBeChecked();

    await userEvent.click(control);

    // The dialog is portalled out of the story's canvas.
    const dialog = within(document.body).getByRole("alertdialog");
    await expect(dialog).toHaveTextContent("It stays on until you turn it off again.");

    await userEvent.click(within(dialog).getByRole("button", { name: "Allow it" }));

    await expect(control).toBeChecked();
  },
};

/**
 * A credential is offered for replacement rather than shown, because the page
 * is never told what the service holds — only that it holds one.
 */
export const OffersToReplaceACredentialItWasNeverTold: Story = {
  play: async ({ canvas }) => {
    const stored = canvas.getByLabelText("Client secret");
    await expect(stored).toHaveValue("");
    await expect(stored).toHaveAttribute("placeholder", "Stored — type to replace");

    await expect(canvas.getByLabelText("Webhook token")).toHaveValue("");
    await expect(canvas.getByLabelText("Pushover application token")).toHaveValue("");
  },
};

/**
 * A section is saved on its own, to the endpoint that owns it, carrying the
 * whole of that section and nothing from any other.
 */
export const SavesOneSectionOnItsOwn: Story = {
  decorators: [
    (Story) => (
      <StubbedFetch respond={respond}>
        <Story />
      </StubbedFetch>
    ),
  ],
  play: async ({ canvas }) => {
    written.length = 0;
    const hours = canvas.getByLabelText("Call the library stale after (hours)");
    await userEvent.clear(hours);
    await userEvent.type(hours, "30");

    await userEvent.click(canvas.getByRole("button", { name: "Save Sync" }));

    await waitFor(() => expect(written).toHaveLength(1));
    await expect(written[0]?.url).toContain("/v1/settings/sync");
    // Hours on the page, seconds on the wire.
    await expect(written[0]?.body).toEqual({
      allowEmptySourceDeletion: false,
      staleAfterSeconds: 30 * 3600,
      initialDelaySeconds: 60,
    });
    await expect(await canvas.findByText(/^Saved\./)).toBeVisible();
  },
};

/**
 * Only the credential that was typed into is sent, and it goes to the section
 * that owns it rather than to a page-wide list of credentials.
 */
export const SendsOnlyTheCredentialThatWasTyped: Story = {
  decorators: [
    (Story) => (
      <StubbedFetch respond={respond}>
        <Story />
      </StubbedFetch>
    ),
  ],
  play: async ({ canvas }) => {
    written.length = 0;
    await userEvent.type(canvas.getByLabelText("Password (Komoot)"), "opensesame");

    await userEvent.click(canvas.getByRole("button", { name: "Save Komoot" }));

    await waitFor(() => expect(written).toHaveLength(1));
    await expect(written[0]?.url).toContain("/v1/settings/sources/komoot");
    await expect(written[0]?.body.password).toBe("opensesame");
    await expect(written[0]?.body.email).toBeUndefined();
  },
};

export const SendsOnlyTheAlertsThatWereSwitched: Story = {
  decorators: [
    (Story) => (
      <StubbedFetch respond={respond}>
        <Story />
      </StubbedFetch>
    ),
  ],
  play: async ({ canvas }) => {
    written.length = 0;
    await expect(
      canvas.getByRole("switch", { name: "Read from VeloPlanner: Library could not be read" }),
    ).toBeChecked();
    await expect(
      canvas.getByRole("switch", { name: "Write to Wahoo: Wahoo could not complete the write" }),
    ).not.toBeChecked();

    await userEvent.click(
      canvas.getByRole("switch", { name: "Read from VeloPlanner: Library could not be read" }),
    );
    await userEvent.click(
      canvas.getByRole("switch", { name: "Read from VeloPlanner: Library could not be read" }),
    );
    await userEvent.click(
      canvas.getByRole("switch", { name: "Surface index: Surface index could not be rebuilt" }),
    );

    await userEvent.click(canvas.getByRole("button", { name: "Save Alerts" }));

    await waitFor(() => expect(written).toHaveLength(1));
    await expect(written[0]?.url).toContain("/v1/settings/alerts");
    await expect(written[0]?.body).toEqual({
      alerts: [{ task: "surface:index", alert: "build", enabled: false }],
    });
  },
};

export const SavesTheServiceTimezone: Story = {
  decorators: [
    (Story) => (
      <StubbedFetch respond={respond}>
        <Story />
      </StubbedFetch>
    ),
  ],
  play: async ({ canvas }) => {
    written.length = 0;
    const zone = canvas.getByLabelText("IANA zone");
    await expect(zone).toHaveValue("Europe/Berlin");

    await userEvent.clear(zone);
    await userEvent.type(zone, "Europe/Lisbon");
    await userEvent.click(canvas.getByRole("button", { name: "Save Timezone" }));

    await waitFor(() => expect(written).toHaveLength(1));
    await expect(written[0]?.url).toContain("/v1/settings/timezone");
    await expect(written[0]?.body).toEqual({ timezone: "Europe/Lisbon" });
  },
};

/**
 * A basemap is drawn as it was last saved: the browser may only reach the
 * origins the service has already permitted, so a typed URL waits for the save.
 */
export const PreviewsABasemapOnlyAsSaved: Story = {
  play: async ({ canvas }) => {
    await expect(canvas.queryByText("Save to preview")).not.toBeInTheDocument();

    await userEvent.click(canvas.getByRole("button", { name: "Edit basemap 1" }));
    const url = canvas.getByLabelText("Style URL");
    await userEvent.type(url, "?edited");

    await expect(canvas.getByText("Save to preview")).toBeInTheDocument();

    // A new entry has nothing saved to show, so it opens straight onto its fields.
    await userEvent.click(canvas.getByRole("button", { name: "Add a basemap" }));
    await expect(
      canvas.getByRole("button", { name: "Finish editing basemap 2" }),
    ).toHaveTextContent("Done");
    await expect(canvas.getAllByText("Save to preview")).toHaveLength(1);

    // Another row's saved URL is still unsaved in this one.
    await userEvent.type(
      canvas.getAllByLabelText("Style URL")[1] as HTMLElement,
      "https://tiles.example.test/streets.json",
    );
    await expect(canvas.getAllByText("Save to preview")).toHaveLength(2);
  },
};

interface Written {
  url: string;
  // biome-ignore lint/suspicious/noExplicitAny: the body under assertion is one section of a settings document
  body: any;
}

const written: Written[] = [];

/** Records the write and answers both it and the read that follows it. */
const respond: typeof fetch = async (input, init) => {
  if (init?.method === "PUT") {
    written.push({ url: String(input), body: JSON.parse(String(init.body)) });
  }

  return new Response(JSON.stringify(settings), {
    status: 200,
    headers: { "Content-Type": "application/json" },
  });
};
