import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { ApiToken } from "../../api/types";
import { ApiTokens } from "./ApiTokens";

const token = (id: number, name: string, writable = false): ApiToken => ({
  id,
  name,
  owner: "admin@example.test",
  writable,
  createdAt: "2026-12-31T10:00:00Z",
  expiresAt: "2027-01-30T10:00:00Z",
});

/** A service holding `tokens`, whose writes fail when `failing`. */
function serve(tokens: ApiToken[], failing = false) {
  const requests: { method: string; url: string; body: unknown }[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string, init?: RequestInit) => {
      const method = init?.method ?? "GET";
      requests.push({ method, url, body: init?.body ? JSON.parse(String(init.body)) : undefined });
      if (method === "GET") {
        return new Response(JSON.stringify({ tokens }), { status: 200 });
      }
      if (failing) {
        return new Response(JSON.stringify({ error: { code: "unavailable", message: "" } }), {
          status: 503,
        });
      }
      if (method === "DELETE") {
        tokens.splice(0, 1);
        return new Response(null, { status: 204 });
      }
      const created = token(9, "Claude");
      tokens.unshift(created);
      return new Response(JSON.stringify({ value: "domestique_value", token: created }), {
        status: 201,
      });
    }),
  );
  render(
    <QueryClientProvider
      client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}
    >
      <ApiTokens />
    </QueryClientProvider>,
  );

  return requests;
}

afterEach(() => vi.unstubAllGlobals());

describe("ApiTokens", () => {
  it("lists what each token may do and when it ends", async () => {
    serve([token(2, "Deploys", true), token(1, "Reader")]);

    const row = await screen.findByRole("row", { name: /Deploys/ });
    expect(within(row).getByText("Can make changes")).toBeInTheDocument();
    expect(within(row).getByText(/30 Jan 2027/)).toBeInTheDocument();
    expect(
      within(screen.getByRole("row", { name: /Reader/ })).getByText("Read-only"),
    ).toBeVisible();
    expect(screen.queryByText(/admin@example.test/)).not.toBeInTheDocument();
  });

  it("names the owners once there is more than one", async () => {
    serve([token(1, "Mine"), { ...token(2, "Theirs"), owner: "other@example.test" }]);

    expect(await screen.findByText(/other@example.test/)).toBeInTheDocument();
  });

  it("creates a read-only token unless told otherwise, and shows its value once", async () => {
    const user = userEvent.setup();
    const requests = serve([]);
    expect(await screen.findByText("No token exists.")).toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "New token" }));
    expect(screen.getByRole("button", { name: "Create token" })).toBeDisabled();
    await user.type(screen.getByLabelText("Name"), " Claude ");
    await user.click(screen.getByRole("button", { name: "7 days" }));
    await user.click(screen.getByRole("button", { name: "Create token" }));

    expect(await screen.findByLabelText("Token value")).toHaveValue("domestique_value");
    expect(requests.find(({ method }) => method === "POST")).toMatchObject({
      url: "/v1/tokens",
      body: { name: "Claude", writable: false, expiresInDays: 7 },
    });

    await user.click(screen.getByRole("button", { name: "Copy" }));
    expect(await screen.findByRole("button", { name: "Copied" })).toBeInTheDocument();
    expect(await navigator.clipboard.readText()).toBe("domestique_value");

    await user.click(screen.getByRole("button", { name: "Done" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    await user.click(screen.getByRole("button", { name: "New token" }));
    expect(screen.queryByLabelText("Token value")).not.toBeInTheDocument();
  });

  it("makes a token without an expiry only when asked, and lists it as such", async () => {
    const { expiresAt: _, ...forever } = token(5, "Forever");
    const requests = serve([forever]);
    const row = await screen.findByRole("row", { name: /Forever/ });
    expect(within(row).getAllByRole("cell")[2]).toHaveTextContent("Expires never");

    await userEvent.click(screen.getByRole("button", { name: "New token" }));
    await userEvent.type(screen.getByLabelText("Name"), "Claude");
    await userEvent.click(screen.getByRole("button", { name: "Never" }));
    await userEvent.click(screen.getByRole("button", { name: "Create token" }));

    await screen.findByLabelText("Token value");
    expect(requests.find(({ method }) => method === "POST")?.body).toMatchObject({
      expiresInDays: null,
    });
  });

  it("asks for changes only when switched on", async () => {
    const requests = serve([]);
    await userEvent.click(await screen.findByRole("button", { name: "New token" }));
    await userEvent.type(screen.getByLabelText("Name"), "Claude");
    await userEvent.click(screen.getByRole("switch", { name: "Allow changes" }));
    await userEvent.click(screen.getByRole("button", { name: "Create token" }));

    await screen.findByLabelText("Token value");
    expect(requests.find(({ method }) => method === "POST")?.body).toMatchObject({
      writable: true,
      expiresInDays: 30,
    });
  });

  it("revokes only after asking", async () => {
    const requests = serve([token(4, "Reader")]);

    await userEvent.click(await screen.findByRole("button", { name: "Revoke Reader" }));
    expect(requests.some(({ method }) => method === "DELETE")).toBe(false);
    await userEvent.click(screen.getByRole("button", { name: "Revoke token" }));

    expect(await screen.findByText("No token exists.")).toBeInTheDocument();
    expect(requests.find(({ method }) => method === "DELETE")?.url).toBe("/v1/tokens/4");
  });

  it("says so when a write fails", async () => {
    serve([token(4, "Reader")], true);

    await userEvent.click(await screen.findByRole("button", { name: "Revoke Reader" }));
    await userEvent.click(screen.getByRole("button", { name: "Revoke token" }));
    expect(await screen.findByText("The token was not revoked. It still works.")).toBeVisible();
    await userEvent.click(screen.getByRole("button", { name: "Cancel" }));

    await userEvent.click(await screen.findByRole("button", { name: "New token" }));
    await userEvent.type(screen.getByLabelText("Name"), "Claude");
    await userEvent.click(screen.getByRole("button", { name: "Create token" }));
    expect(await screen.findByText("The token was not created.")).toBeVisible();
  });
});
