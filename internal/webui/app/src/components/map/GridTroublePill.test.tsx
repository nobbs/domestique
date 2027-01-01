import { onlineManager, QueryClient, QueryClientProvider, useQuery } from "@tanstack/react-query";
import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { createRef } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { GridTroublePill } from "./GridTroublePill";

const read = vi.fn<() => Promise<string>>();

/** An overlay as the cache sees one: a grid query that only runs while it is on. */
function Overlay({ name, on }: { name: string; on: boolean }) {
  useQuery({ queryKey: [name, 1], queryFn: read, enabled: on });

  return null;
}

let client: QueryClient;
const weatherButton = createRef<HTMLButtonElement>();

const view = (overlay: { name: string; on: boolean }) => (
  <QueryClientProvider client={client}>
    <Overlay {...overlay} />
    <GridTroublePill
      returnFocus={weatherButton}
      insets={{ top: 0, right: 0, bottom: 300, left: 400 }}
    />
    <button ref={weatherButton} type="button">
      Weather
    </button>
  </QueryClientProvider>
);

describe("GridTroublePill", () => {
  beforeEach(() => {
    client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    read.mockReset();
  });

  afterEach(() => onlineManager.setOnline(true));

  it("says an overlay could not load, and goes away once a repeat succeeds", async () => {
    read.mockRejectedValueOnce(new Error("unavailable")).mockResolvedValueOnce("grid");
    render(view({ name: "wind-grid", on: true }));

    expect(await screen.findByRole("alert")).toHaveTextContent("Weather could not be loaded");
    fireEvent.click(screen.getByRole("button", { name: "Try again" }));

    await waitFor(() => expect(screen.queryByRole("alert")).not.toBeInTheDocument());
    expect(read).toHaveBeenCalledTimes(2);
  });

  it("goes away with the overlay that failed, whose failure stays in the cache", async () => {
    read.mockRejectedValue(new Error("unavailable"));
    const { rerender } = render(view({ name: "wind-grid", on: true }));
    await screen.findByRole("alert");

    rerender(view({ name: "wind-grid", on: false }));
    await waitFor(() => expect(screen.queryByRole("alert")).not.toBeInTheDocument());
  });

  it("keeps the keyboard on the button through a repeat, then gives it to the weather button", async () => {
    let arrive: (grid: string) => void = () => {};
    read.mockRejectedValueOnce(new Error("unavailable")).mockReturnValueOnce(
      new Promise((resolve) => {
        arrive = resolve;
      }),
    );
    render(view({ name: "wind-grid", on: true }));
    const button = await screen.findByRole("button", { name: "Try again" });
    button.focus();
    fireEvent.click(button);

    await waitFor(() => expect(button).toHaveAttribute("aria-disabled", "true"));
    expect(button).toHaveFocus();
    fireEvent.click(button);
    expect(read).toHaveBeenCalledTimes(2);

    await act(async () => arrive("grid"));
    await waitFor(() => expect(button).not.toBeInTheDocument());
    expect(weatherButton.current).toHaveFocus();
  });

  it("says there is no connection while a fetch waits for one, and loads once it is back", async () => {
    onlineManager.setOnline(false);
    read.mockResolvedValue("grid");
    render(view({ name: "wind-grid", on: true }));

    expect(await screen.findByRole("alert")).toHaveTextContent("No connection");
    expect(screen.queryByRole("button", { name: "Try again" })).not.toBeInTheDocument();

    act(() => onlineManager.setOnline(true));
    await waitFor(() => expect(screen.queryByRole("alert")).not.toBeInTheDocument());
    expect(read).toHaveBeenCalledTimes(1);
  });

  it("centres on the map the panels leave free", async () => {
    read.mockRejectedValue(new Error("unavailable"));
    render(view({ name: "wind-grid", on: true }));
    const pill = (await screen.findByRole("alert")).parentElement;

    expect(pill?.style.getPropertyValue("--pill-shift")).toBe("200px");
  });

  it("says nothing of a failure that is no weather overlay's", async () => {
    read.mockRejectedValue(new Error("unavailable"));
    render(view({ name: "routes", on: true }));
    await waitFor(() => expect(client.getQueryState(["routes", 1])?.status).toBe("error"));

    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });
});
