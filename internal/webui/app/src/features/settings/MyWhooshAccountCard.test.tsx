import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { riderProfileQuery } from "../../api/queries";
import type { RiderProfile } from "../../api/types";
import { seedQuery } from "../../test/seedQuery";
import { MyWhooshAccountCard } from "./MyWhooshAccountCard";

type Account = RiderProfile["mywhoosh"];

const PATH = "/v1/settings/rider/credentials/mywhoosh";
const stored = { emailSet: true, passwordSet: true };
const checkedAt = "2027-01-01T14:20:00Z";

const view = (mywhoosh: Account): RiderProfile => ({
  profile: {},
  suggestions: {},
  zwift: { emailSet: false, passwordSet: false, signInRefused: false },
  mywhoosh,
  wahoo: { emailSet: false, passwordSet: false, signInRefused: false },
});

function show(account?: Account) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false, staleTime: Number.POSITIVE_INFINITY } },
  });
  if (account) {
    seedQuery(client, riderProfileQuery().queryKey, view(account));
  }
  render(
    <QueryClientProvider client={client}>
      <MyWhooshAccountCard />
    </QueryClientProvider>,
  );
}

/** Answers every read with what `answer` holds at that moment, and every write with `status`. */
function serve(answer: { account: Account }, status = 204) {
  const fetchMock = vi.fn(async (_input: RequestInfo | URL, init?: RequestInit) =>
    (init?.method ?? "GET") === "GET"
      ? new Response(JSON.stringify(view(answer.account)), { status: 200 })
      : new Response(status === 204 ? null : "{}", { status }),
  );
  vi.stubGlobal("fetch", fetchMock);

  return {
    writes: () => fetchMock.mock.calls.filter(([input]) => input === PATH).map(([, init]) => init),
    reads: () => fetchMock.mock.calls.filter(([input]) => input !== PATH).length,
  };
}

const button = (name: string) => screen.getByRole("button", { name });
const STANDING = { name: "MyWhoosh connection" };
const standing = () => screen.getByRole("status", STANDING);
const type = (label: string, value: string) =>
  fireEvent.change(screen.getByLabelText(label), { target: { value } });

afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

describe("MyWhooshAccountCard", () => {
  it("asks for both credentials until both are stored", () => {
    show({ emailSet: true, passwordSet: false });

    expect(screen.getByLabelText("Email").getAttribute("placeholder")).toContain("Stored");
    expect(screen.getByLabelText("Password")).toHaveAttribute("placeholder", "Not set");
    expect(screen.queryByRole("status", STANDING)).not.toBeInTheDocument();
  });

  it.each([
    ["connected", "Connected", "Checked"],
    ["approval", "Waiting for your approval", "Approve it there"],
    ["busy", "Signed in on another device", "never signs yours out"],
    ["unreachable", "MyWhoosh did not answer", "made automatically"],
    ["changed", "MyWhoosh has changed something", "until the service is updated"],
  ] as const)("says what a check that came to %s means", (lastCheck, title, note) => {
    show({ ...stored, lastCheck, checkedAt });

    expect(standing()).toHaveTextContent(title);
    expect(standing()).toHaveTextContent(note);
    expect(standing()).toHaveTextContent("Checked 1 Jan 2027");
    expect(screen.queryByLabelText("Password")).not.toBeInTheDocument();
  });

  it("opens the form after a refusal, which only typing them again resolves", () => {
    show({ ...stored, lastCheck: "refused", checkedAt });

    expect(standing()).toHaveTextContent("Sign-in refused");
    expect(screen.getByLabelText("Password")).toBeInTheDocument();
  });

  it("says that a stored account has not been checked", () => {
    show(stored);

    expect(standing()).toHaveTextContent("Not checked yet");
  });

  it("opens and closes the form of a connected account", () => {
    show({ ...stored, lastCheck: "connected", checkedAt });

    fireEvent.click(button("Change sign-in: MyWhoosh account"));
    expect(screen.getByLabelText("Email")).toBeInTheDocument();
    fireEvent.click(button("Cancel"));
    expect(screen.queryByLabelText("Email")).not.toBeInTheDocument();
  });

  it("saves only what was typed, then follows the check until it has an answer", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const answer: { account: Account } = { account: stored };
    const calls = serve(answer);
    show({ ...stored, lastCheck: "refused", checkedAt });

    type("Password", "new");
    fireEvent.click(button("Save MyWhoosh account"));
    await waitFor(() => expect(standing()).toHaveTextContent("Checking your account"));
    expect(calls.writes()).toMatchObject([{ method: "PUT", body: '{"password":"new"}' }]);

    answer.account = { ...stored, lastCheck: "approval", checkedAt };
    await act(() => vi.advanceTimersByTimeAsync(2_000));
    await waitFor(() => expect(standing()).toHaveTextContent("Waiting for your approval"));
    const reads = calls.reads();
    await act(() => vi.advanceTimersByTimeAsync(20_000));
    expect(calls.reads()).toBe(reads);
  });

  it("stops following a check that never answers", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const calls = serve({ account: stored });
    show({ ...stored, lastCheck: "approval", checkedAt });

    fireEvent.click(button("Check MyWhoosh again"));
    await waitFor(() => expect(standing()).toHaveTextContent("Checking your account"));
    expect(calls.writes()).toMatchObject([{ method: "PUT", body: "{}" }]);

    await act(() => vi.advanceTimersByTimeAsync(95_000));
    expect(standing()).toHaveTextContent("Not checked yet");
  });

  it("disconnects with a DELETE", async () => {
    const calls = serve({ account: { emailSet: false, passwordSet: false } });
    show({ ...stored, lastCheck: "connected", checkedAt });

    fireEvent.click(button("Disconnect MyWhoosh account"));
    await waitFor(() => expect(screen.getByLabelText("Email")).toBeInTheDocument());
    expect(calls.writes()).toMatchObject([{ method: "DELETE" }]);
  });

  it("says when a write did not take effect", async () => {
    const account: Account = { ...stored, lastCheck: "connected", checkedAt };
    serve({ account }, 503);
    show(account);

    fireEvent.click(button("Check MyWhoosh again"));
    expect(await screen.findByText("Your MyWhoosh account was not saved.")).toBeInTheDocument();
    fireEvent.click(button("Disconnect MyWhoosh account"));
    expect(
      await screen.findByText("Your MyWhoosh account was not disconnected."),
    ).toBeInTheDocument();
  });

  it("says so when the service did not answer the read", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async () => new Response("{}", { status: 503 })),
    );
    show();

    expect(screen.getByRole("status", { name: "Loading your MyWhoosh account" })).toBeVisible();
    expect(await screen.findByRole("alert")).toHaveTextContent(
      "The service did not say what your MyWhoosh account holds.",
    );
  });
});
