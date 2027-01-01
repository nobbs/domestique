import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import { riderProfileQuery } from "../../api/queries";
import type { RiderProfile as RiderProfileView } from "../../api/types";
import { seedQuery } from "../../test/seedQuery";
import { RiderProfile } from "./RiderProfile";

function show(view: RiderProfileView) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false, staleTime: Number.POSITIVE_INFINITY } },
  });
  seedQuery(client, riderProfileQuery().queryKey, view);
  render(
    <QueryClientProvider client={client}>
      <RiderProfile />
    </QueryClientProvider>,
  );
}

afterEach(() => {
  vi.unstubAllGlobals();
});

describe("RiderProfile", () => {
  it("fills each box from the rider's stored parameters", () => {
    show({
      profile: {
        maxHeartRateBpm: 188,
        riderMassKg: 74.5,
        dragAreaM2: 0.4,
        rollingResistance: 0.008,
      },
      suggestions: {},
      zwift: { emailSet: false, passwordSet: false, signInRefused: false },
      mywhoosh: { emailSet: false, passwordSet: false },
      wahoo: { emailSet: false, passwordSet: false, signInRefused: false },
    });

    expect(screen.getByLabelText("Maximum heart rate (bpm)")).toHaveValue(188);
    expect(screen.getByLabelText("Rider mass (kg)")).toHaveValue(74.5);
    expect(screen.getByLabelText("Functional threshold power (W)")).toHaveValue(null);
    expect(screen.getByLabelText("Drag area (m²)")).toHaveValue(0.4);
    expect(screen.getByLabelText("Rolling resistance")).toHaveValue(0.008);
  });

  // A suggestion is offered beside the field it is about and applied to none of
  // them: nothing uses one until the rider has taken it and saved it.
  it("offers a suggestion only where the rides carry that sensor", () => {
    show({
      profile: {},
      suggestions: { maxHeartRateBpm: 183.4 },
      zwift: { emailSet: false, passwordSet: false, signInRefused: false },
      mywhoosh: { emailSet: false, passwordSet: false },
      wahoo: { emailSet: false, passwordSet: false, signInRefused: false },
    });

    expect(screen.getByText(/Your rides of the last 90 days suggest 183 bpm/)).toBeInTheDocument();
    expect(screen.queryByText(/suggest \d+ W/)).not.toBeInTheDocument();
    expect(screen.getByLabelText("Maximum heart rate (bpm)")).toHaveValue(null);
  });

  it("steps a field by its own precision", async () => {
    show({
      profile: { riderMassKg: 74.5, maxHeartRateBpm: 188 },
      suggestions: {},
      zwift: { emailSet: false, passwordSet: false, signInRefused: false },
      mywhoosh: { emailSet: false, passwordSet: false },
      wahoo: { emailSet: false, passwordSet: false, signInRefused: false },
    });
    const field = (label: string) => {
      const input = screen.getByLabelText(label);
      return within(input.closest("[data-slot=input-group]") as HTMLElement);
    };

    await userEvent.click(field("Rider mass (kg)").getByRole("button", { name: "Increase" }));
    await userEvent.click(
      field("Maximum heart rate (bpm)").getByRole("button", { name: "Decrease" }),
    );

    expect(screen.getByLabelText("Rider mass (kg)")).toHaveValue(74.6);
    expect(screen.getByLabelText("Maximum heart rate (bpm)")).toHaveValue(187);
  });

  it("fills a field with its suggestion only when the rider takes it", async () => {
    show({
      profile: {},
      suggestions: { maxHeartRateBpm: 183.4 },
      zwift: { emailSet: false, passwordSet: false, signInRefused: false },
      mywhoosh: { emailSet: false, passwordSet: false },
      wahoo: { emailSet: false, passwordSet: false, signInRefused: false },
    });

    await userEvent.click(
      screen.getByRole("button", { name: "Use the suggested maximum heart rate, 183 bpm" }),
    );

    expect(screen.getByLabelText("Maximum heart rate (bpm)")).toHaveValue(183);
  });

  // Two figures beside FTP, each taken on its own: the rider's dated ride and
  // what Zwift holds. Neither is applied until the rider picks one.
  it("offers the dated ride estimate and Zwift's FTP side by side", async () => {
    show({
      profile: { functionalThresholdPowerWatts: 249 },
      suggestions: {
        functionalThresholdPowerWatts: 194.8,
        functionalThresholdPowerFrom: "2025-12-03T17:00:00Z",
        zwift: { functionalThresholdPowerWatts: 249, readAt: "2026-09-27T12:00:00Z" },
      },
      zwift: { emailSet: true, passwordSet: true, signInRefused: false },
      mywhoosh: { emailSet: false, passwordSet: false },
      wahoo: { emailSet: false, passwordSet: false, signInRefused: false },
    });

    expect(
      screen.getByText(/Your ride of .*2025 suggests 195 W\. Zwift holds 249 W\./),
    ).toBeInTheDocument();
    const field = screen.getByLabelText("Functional threshold power (W)");
    expect(field).toHaveValue(249);

    await userEvent.click(
      screen.getByRole("button", { name: "Use the suggested functional threshold power, 195 W" }),
    );
    expect(field).toHaveValue(195);
    await userEvent.click(
      screen.getByRole("button", { name: "Use Zwift's functional threshold power, 249 W" }),
    );
    expect(field).toHaveValue(249);
  });

  it("sends the whole profile, leaving out a box the rider cleared", async () => {
    const fetchMock = vi.fn(
      async (_input: RequestInfo | URL, _init?: RequestInit) =>
        new Response(JSON.stringify({ profile: {}, suggestions: {} }), { status: 200 }),
    );
    vi.stubGlobal("fetch", fetchMock);
    show({
      profile: { maxHeartRateBpm: 188, bikeMassKg: 8.4 },
      suggestions: {},
      zwift: { emailSet: false, passwordSet: false, signInRefused: false },
      mywhoosh: { emailSet: false, passwordSet: false },
      wahoo: { emailSet: false, passwordSet: false, signInRefused: false },
    });

    await userEvent.clear(screen.getByLabelText("Bike mass (kg)"));
    await userEvent.type(screen.getByLabelText("Rider mass (kg)"), "74.5");
    await userEvent.type(screen.getByLabelText("Drag area (m²)"), "0.4");
    await userEvent.type(screen.getByLabelText("Rolling resistance"), "0.008");
    await userEvent.click(screen.getByRole("button", { name: "Save rider profile" }));

    await waitFor(() => expect(fetchMock).toHaveBeenCalled());
    const call = fetchMock.mock.calls.find((each) => each[0] === "/v1/settings/rider");
    expect(call?.[1]).toMatchObject({
      method: "PUT",
      body: JSON.stringify({
        maxHeartRateBpm: 188,
        riderMassKg: 74.5,
        dragAreaM2: 0.4,
        rollingResistance: 0.008,
      }),
    });
  });

  it("says so when the service did not answer the read", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(
        async (_input: RequestInfo | URL, _init?: RequestInit) =>
          new Response("{}", { status: 503 }),
      ),
    );
    const client = new QueryClient({
      defaultOptions: { queries: { retry: false, staleTime: Number.POSITIVE_INFINITY } },
    });
    render(
      <QueryClientProvider client={client}>
        <RiderProfile />
      </QueryClientProvider>,
    );

    expect(screen.getByRole("status", { name: "Loading your rider profile" })).toBeInTheDocument();
    await waitFor(() =>
      expect(screen.getByRole("alert")).toHaveTextContent(
        "The service did not say what your profile holds.",
      ),
    );
  });

  it("says so when the save was refused", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(
        async (_input: RequestInfo | URL, _init?: RequestInit) =>
          new Response("{}", { status: 400 }),
      ),
    );
    show({
      profile: { maxHeartRateBpm: 188 },
      suggestions: {},
      zwift: { emailSet: false, passwordSet: false, signInRefused: false },
      mywhoosh: { emailSet: false, passwordSet: false },
      wahoo: { emailSet: false, passwordSet: false, signInRefused: false },
    });

    await userEvent.click(screen.getByRole("button", { name: "Save rider profile" }));

    await waitFor(() => expect(screen.getByRole("alert")).toBeInTheDocument());
  });
});
