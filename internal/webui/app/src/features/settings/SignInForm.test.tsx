import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import { riderProfileQuery } from "../../api/queries";
import type { RiderProfile } from "../../api/types";
import { seedQuery } from "../../test/seedQuery";
import { MyWhooshAccountCard } from "./MyWhooshAccountCard";
import { WahooDeviceCard } from "./WahooDeviceCard";
import { ZwiftAccountCard } from "./ZwiftAccountCard";

const pair = (set: boolean) => ({ emailSet: set, passwordSet: set });

/** A service holding all three pairs, or none once one was disconnected. */
function service({ status = 204, held }: { status?: number; held?: Promise<void> } = {}) {
  let stored = true;
  const view = () =>
    ({
      profile: {},
      suggestions: {},
      zwift: { ...pair(stored), signInRefused: false },
      mywhoosh: pair(stored),
      wahoo: { ...pair(stored), signInRefused: false },
    }) satisfies RiderProfile;
  vi.stubGlobal(
    "fetch",
    vi.fn(async (_input: RequestInfo | URL, init?: RequestInit) => {
      if (init?.method !== "PUT" && init?.method !== "DELETE") {
        return new Response(JSON.stringify(view()), { status: 200 });
      }
      await held;
      if (status !== 204) {
        return new Response("{}", { status });
      }
      stored = init.method === "PUT";

      return new Response(null, { status });
    }),
  );

  return view();
}

const button = (name: string) => screen.getByRole("button", { name });

describe.each([
  ["Zwift account", ZwiftAccountCard],
  ["MyWhoosh account", MyWhooshAccountCard],
  ["Wahoo device sign-in", WahooDeviceCard],
])("the sign-in form of the %s", (name, Card) => {
  function show(view: RiderProfile) {
    const client = new QueryClient({
      defaultOptions: { queries: { retry: false, staleTime: Number.POSITIVE_INFINITY } },
    });
    seedQuery(client, riderProfileQuery().queryKey, view);
    render(
      <QueryClientProvider client={client}>
        <Card />
        <button type="button">Elsewhere</button>
      </QueryClientProvider>,
    );
  }

  const change = `Change sign-in: ${name}`;

  async function typePassword() {
    await userEvent.click(button(change));
    await userEvent.type(screen.getByLabelText("Password"), "opensesame");
  }

  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it("moves the keyboard into the form, and back to what opened it on cancel", async () => {
    show(service());

    await userEvent.click(button(change));
    expect(screen.getByLabelText("Email")).toHaveFocus();
    expect(screen.getByRole("form", { name })).toBeInTheDocument();

    await userEvent.click(button("Cancel"));
    expect(button(change)).toHaveFocus();
  });

  it("returns the keyboard to what opened the form after a save", async () => {
    show(service());

    await typePassword();
    await userEvent.click(button(`Save ${name}`));

    await waitFor(() => expect(button(change)).toHaveFocus());
  });

  it("moves the keyboard to the empty form after a disconnect", async () => {
    show(service());

    await userEvent.click(button(`Disconnect ${name}`));

    await waitFor(() => expect(screen.getByLabelText("Email")).toHaveFocus());
  });

  it("offers no cancel while a save runs, and leaves a rider who went on alone", async () => {
    let answer = () => {};
    show(
      service({
        held: new Promise((resolve) => {
          answer = resolve;
        }),
      }),
    );

    await typePassword();
    await userEvent.click(button(`Save ${name}`));
    expect(button("Cancel")).toBeDisabled();

    await userEvent.click(button("Elsewhere"));
    answer();
    await waitFor(() => expect(button(change)).toBeInTheDocument());
    expect(button("Elsewhere")).toHaveFocus();
  });

  it("forgets a failed save on cancel", async () => {
    show(service({ status: 503 }));

    await typePassword();
    await userEvent.click(button(`Save ${name}`));
    expect(await screen.findByRole("alert")).toHaveTextContent(`Your ${name} was not saved.`);

    await userEvent.click(button("Cancel"));
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });
});
