import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";

const map = vi.hoisted(() => ({
  flyTo: vi.fn(),
  getZoom: vi.fn(() => 10),
  zoomIn: vi.fn(),
  zoomOut: vi.fn(),
  // What the compass rides on; its behavior has its own suite.
  getBearing: vi.fn(() => 0),
  getPitch: vi.fn(() => 0),
  easeTo: vi.fn(),
  on: vi.fn(),
  off: vi.fn(),
}));
const mapReady = vi.hoisted(() => ({ value: true }));

vi.mock("react-map-gl/maplibre", () => ({
  Marker: ({ children, className }: { children?: React.ReactNode; className?: string }) => (
    <div data-testid="marker" className={className}>
      {children}
    </div>
  ),
  useMap: () => ({ current: mapReady.value ? map : null }),
}));

const { MapControls } = await import("./MapControls");

afterEach(() => {
  map.flyTo.mockReset();
  map.getZoom.mockReset();
  map.getZoom.mockReturnValue(10);
  map.zoomIn.mockReset();
  map.zoomOut.mockReset();
  mapReady.value = true;
  vi.unstubAllGlobals();
});

describe("MapControls", () => {
  it("uses the loaded map for zoom and an available location", async () => {
    vi.stubGlobal("navigator", {
      geolocation: {
        getCurrentPosition: (
          found: (position: { coords: { latitude: number; longitude: number } }) => void,
        ) => found({ coords: { latitude: 49, longitude: 8 } }),
      },
    });
    render(<MapControls />);

    await userEvent.click(screen.getByRole("button", { name: "Zoom in" }));
    await userEvent.click(screen.getByRole("button", { name: "Zoom out" }));
    await userEvent.click(screen.getByRole("button", { name: "Find my location" }));

    // The press travels with each move, which is how the planner tells it from its own framing.
    const pressed = { originalEvent: expect.any(MouseEvent) };
    expect(map.zoomIn).toHaveBeenCalledExactlyOnceWith({}, pressed);
    expect(map.zoomOut).toHaveBeenCalledExactlyOnceWith({}, pressed);
    expect(map.flyTo).toHaveBeenCalledWith({ center: [8, 49], zoom: 12 }, pressed);
    expect(screen.getByRole("img", { name: "Your location" })).toBeInTheDocument();
    // The planner ignores clicks on a marker, so the pin must let them through to the map.
    expect(screen.getByTestId("marker")).toHaveClass("pointer-events-none");
  });

  it("does not read the map while it is unavailable", async () => {
    const getCurrentPosition = vi.fn();
    mapReady.value = false;
    vi.stubGlobal("navigator", { geolocation: { getCurrentPosition } });
    render(<MapControls />);

    expect(screen.getByRole("button", { name: "Find my location" })).toBeDisabled();
    expect(screen.getByRole("button", { name: "Zoom in" })).toBeDisabled();
    expect(screen.getByRole("button", { name: "Zoom out" })).toBeDisabled();

    await userEvent.click(screen.getByRole("button", { name: "Find my location" }));

    expect(getCurrentPosition).not.toHaveBeenCalled();
    expect(map.getZoom).not.toHaveBeenCalled();
  });

  it("omits the geolocate button for a canvas with nothing real to find", () => {
    render(<MapControls hideLocate />);

    expect(screen.queryByRole("button", { name: "Find my location" })).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Zoom in" })).toBeInTheDocument();
  });
});
