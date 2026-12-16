import { act, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ViewportDebugOverlay } from "../ViewportDebugOverlay";
import { isViewportDebugEnabled, setViewportDebugEnabled, syncViewportDebugFromSearch, VIEWPORT_STRIPES } from "@/lib/viewportDebug";

describe("viewportDebug store", () => {
  afterEach(() => {
    setViewportDebugEnabled(false);
    window.localStorage.clear();
  });

  it.each([
    ["?debug=viewport", true],
    ["?debug=off", false],
  ])("applies %s", (search, expected) => {
    setViewportDebugEnabled(!expected);
    syncViewportDebugFromSearch(search);
    expect(isViewportDebugEnabled()).toBe(expected);
  });

  it("keeps the state on this page when storage refuses writes", () => {
    vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => { throw new Error("quota"); });
    setViewportDebugEnabled(true);
    expect(isViewportDebugEnabled()).toBe(true);
    vi.restoreAllMocks();
    setViewportDebugEnabled(false);
  });

  it("ignores unrelated query strings", () => {
    setViewportDebugEnabled(true);
    syncViewportDebugFromSearch("?add=1");
    expect(isViewportDebugEnabled()).toBe(true);
  });
});

describe("ViewportDebugOverlay", () => {
  const writeText = vi.fn<(text: string) => Promise<void>>();

  beforeEach(() => {
    writeText.mockResolvedValue(undefined);
    Object.defineProperty(navigator, "clipboard", { value: { writeText }, configurable: true });
  });

  afterEach(() => {
    act(() => { setViewportDebugEnabled(false); });
    document.documentElement.style.backgroundColor = "";
    vi.restoreAllMocks();
  });

  it("renders nothing until enabled", () => {
    render(<ViewportDebugOverlay />);
    expect(screen.queryByTestId("viewport-debug")).toBeNull();
  });

  it("shows stripes and metrics, paints the canvas and restores it when closed", async () => {
    render(<ViewportDebugOverlay />);
    act(() => { setViewportDebugEnabled(true); });

    expect(screen.getByTestId("viewport-debug")).toBeTruthy();
    expect(document.documentElement.style.backgroundColor).toBe("rgb(255, 0, 255)");
    for (const stripe of VIEWPORT_STRIPES) {
      expect(screen.getByText(`${stripe.label} ${stripe.key}`)).toBeTruthy();
    }
    expect(screen.getByText("safe-area t/r/b/l")).toBeTruthy();

    fireEvent.click(screen.getByRole("button", { name: "Copy" }));
    await act(async () => { await Promise.resolve(); });
    expect(writeText).toHaveBeenCalledWith(expect.stringContaining("inner: "));
    expect(screen.getByRole("button", { name: "Copied" })).toBeTruthy();

    fireEvent.click(screen.getByRole("button", { name: "Close" }));
    expect(screen.queryByTestId("viewport-debug")).toBeNull();
    expect(document.documentElement.style.backgroundColor).toBe("");
    expect(isViewportDebugEnabled()).toBe(false);
  });

  it.each([
    ["missing", undefined],
    ["rejecting", { writeText: () => Promise.reject(new Error("denied")) }],
  ])("explains when the clipboard is %s", async (_name, clipboard) => {
    Object.defineProperty(navigator, "clipboard", { value: clipboard, configurable: true });
    render(<ViewportDebugOverlay />);
    act(() => { setViewportDebugEnabled(true); });

    fireEvent.click(screen.getByRole("button", { name: "Copy" }));
    expect(await screen.findByRole("status")).toBeTruthy();
    expect(screen.getByRole("button", { name: "Copy" })).toBeTruthy();
  });

  it("starts a reopened panel without the previous copy result", async () => {
    render(<ViewportDebugOverlay />);
    act(() => { setViewportDebugEnabled(true); });
    fireEvent.click(screen.getByRole("button", { name: "Copy" }));
    expect(await screen.findByRole("button", { name: "Copied" })).toBeTruthy();

    act(() => { setViewportDebugEnabled(false); });
    act(() => { setViewportDebugEnabled(true); });
    expect(screen.getByRole("button", { name: "Copy" })).toBeTruthy();
  });

  it("ignores a copy that finishes after the panel was closed and reopened", async () => {
    let finish: () => void = () => undefined;
    writeText.mockReturnValue(new Promise<void>((resolve) => { finish = resolve; }));
    render(<ViewportDebugOverlay />);
    act(() => { setViewportDebugEnabled(true); });
    fireEvent.click(screen.getByRole("button", { name: "Copy" }));

    act(() => { setViewportDebugEnabled(false); });
    act(() => { setViewportDebugEnabled(true); });
    await act(async () => { finish(); await Promise.resolve(); });
    expect(screen.getByRole("button", { name: "Copy" })).toBeTruthy();
  });

  it("turns on from ?debug=viewport", () => {
    window.history.replaceState(null, "", "/?debug=viewport");
    render(<ViewportDebugOverlay />);
    expect(screen.getByTestId("viewport-debug")).toBeTruthy();
    window.history.replaceState(null, "", "/");
  });
});
