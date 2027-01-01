import { QueryClient, QueryClientProvider, useQuery } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { GridFailurePill } from "./GridFailurePill";

const read = vi.fn<() => Promise<string>>();

/** An overlay as the cache sees one: a grid query that only runs while it is on. */
function Overlay({ name, on }: { name: string; on: boolean }) {
  useQuery({ queryKey: [name, 1], queryFn: read, enabled: on });

  return null;
}

let client: QueryClient;

const view = (overlay: { name: string; on: boolean }) => (
  <QueryClientProvider client={client}>
    <Overlay {...overlay} />
    <GridFailurePill />
  </QueryClientProvider>
);

describe("GridFailurePill", () => {
  beforeEach(() => {
    client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    read.mockReset();
  });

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

  it("says nothing of a failure that is no weather overlay's", async () => {
    read.mockRejectedValue(new Error("unavailable"));
    render(view({ name: "routes", on: true }));
    await waitFor(() => expect(client.getQueryState(["routes", 1])?.status).toBe("error"));

    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });
});
