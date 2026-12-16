import { act, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { canScrollLeft, SWIPE_STATE_ATTRIBUTE, useSwipeToDismiss } from "../useSwipeToDismiss";

const WIDTH = 400;

function Harness({ onDismiss, enabled = true }: { onDismiss: () => void; enabled?: boolean }) {
  const ref = useSwipeToDismiss<HTMLDivElement>({ enabled, onDismiss });
  return (
    <>
      <div data-slot="sheet-overlay" data-testid="overlay" />
      <div ref={ref} data-testid="sheet">
        <p data-testid="body">content</p>
        <input data-testid="field" />
        <div data-testid="scroller" style={{ overflowX: "auto" }}>
          <span data-testid="scroll-child">wide</span>
        </div>
      </div>
    </>
  );
}

function touch(target: Element, type: string, x: number, y: number, timeStamp: number, fingers = 1) {
  const event = new Event(type, { bubbles: true, cancelable: true });
  const lifted = type === "touchend" || type === "touchcancel";
  const touches = Array.from({ length: lifted ? fingers - 1 : fingers }, () => ({ clientX: x, clientY: y }));
  Object.defineProperty(event, "touches", {
    value: { length: touches.length, item: (index: number) => touches.at(index) ?? null },
  });
  Object.defineProperty(event, "timeStamp", { value: timeStamp });
  act(() => { target.dispatchEvent(event); });
  return event;
}

/** Drags from x=10 to x=10+distance over duration ms, in 5 steps. */
function drag(target: Element, distance: number, { dy = 0, duration = 500 } = {}) {
  touch(target, "touchstart", 10, 100, 0);
  for (let step = 1; step <= 5; step += 1) {
    touch(target, "touchmove", 10 + (distance * step) / 5, 100 + (dy * step) / 5, (duration * step) / 5);
  }
}

describe("useSwipeToDismiss", () => {
  beforeEach(() => {
    vi.useFakeTimers();
    vi.spyOn(Element.prototype, "getBoundingClientRect").mockReturnValue({ width: WIDTH } as DOMRect);
  });

  afterEach(() => {
    vi.useRealTimers();
    vi.restoreAllMocks();
  });

  it("follows the finger, fades the overlay and dismisses past the threshold", () => {
    const onDismiss = vi.fn();
    render(<Harness onDismiss={onDismiss} />);
    const sheet = screen.getByTestId("sheet");

    drag(screen.getByTestId("body"), 200);

    expect(sheet.style.transform).toBe("translate3d(200px, 0, 0)");
    expect(screen.getByTestId("overlay").style.opacity).toBe("0.5");
    expect(sheet.getAttribute(SWIPE_STATE_ATTRIBUTE)).toBe("armed");

    touch(sheet, "touchend", 0, 0, 600);
    expect(sheet.style.transform).toBe(`translate3d(${String(WIDTH)}px, 0, 0)`);
    expect(sheet.hasAttribute(SWIPE_STATE_ATTRIBUTE)).toBe(false);
    expect(onDismiss).not.toHaveBeenCalled();

    act(() => { vi.runAllTimers(); });
    expect(onDismiss).toHaveBeenCalledTimes(1);
  });

  it("springs back when released before the threshold", () => {
    const onDismiss = vi.fn();
    render(<Harness onDismiss={onDismiss} />);
    const sheet = screen.getByTestId("sheet");

    drag(sheet, 80);
    expect(sheet.getAttribute(SWIPE_STATE_ATTRIBUTE)).toBe("dragging");

    touch(sheet, "touchend", 0, 0, 600);
    act(() => { vi.runAllTimers(); });

    expect(sheet.style.transform).toBe("");
    expect(screen.getByTestId("overlay").style.opacity).toBe("");
    expect(onDismiss).not.toHaveBeenCalled();
  });

  it("dismisses on a fast flick shorter than the threshold", () => {
    const onDismiss = vi.fn();
    render(<Harness onDismiss={onDismiss} />);
    const sheet = screen.getByTestId("sheet");

    drag(sheet, 100, { duration: 50 });
    touch(sheet, "touchend", 0, 0, 60);
    act(() => { vi.runAllTimers(); });

    expect(onDismiss).toHaveBeenCalledTimes(1);
  });

  it.each([
    ["a vertical scroll", { distance: 30, dy: 200 }],
    ["a leftward swipe", { distance: -200, dy: 0 }],
  ])("ignores %s", (_name, { distance, dy }) => {
    const onDismiss = vi.fn();
    render(<Harness onDismiss={onDismiss} />);
    const sheet = screen.getByTestId("sheet");

    drag(sheet, distance, { dy });
    touch(sheet, "touchend", 0, 0, 600);
    act(() => { vi.runAllTimers(); });

    expect(sheet.style.transform).toBe("");
    expect(onDismiss).not.toHaveBeenCalled();
  });

  it("prevents native scrolling only once the drag is horizontal", () => {
    render(<Harness onDismiss={vi.fn()} />);
    const sheet = screen.getByTestId("sheet");

    touch(sheet, "touchstart", 10, 100, 0);
    expect(touch(sheet, "touchmove", 14, 100, 10).defaultPrevented).toBe(false);
    expect(touch(sheet, "touchmove", 40, 102, 20).defaultPrevented).toBe(true);
  });

  it("ignores touches that start in form fields or in a scroller that can scroll left", () => {
    const onDismiss = vi.fn();
    render(<Harness onDismiss={onDismiss} />);
    const scroller = screen.getByTestId("scroller");
    scroller.scrollLeft = 50;

    drag(screen.getByTestId("field"), 300);
    expect(screen.getByTestId("sheet").style.transform).toBe("");

    drag(screen.getByTestId("scroll-child"), 300);
    expect(screen.getByTestId("sheet").style.transform).toBe("");
    expect(onDismiss).not.toHaveBeenCalled();
  });

  it("restores the sheet when a second finger interrupts the drag", () => {
    const onDismiss = vi.fn();
    render(<Harness onDismiss={onDismiss} />);
    const sheet = screen.getByTestId("sheet");

    drag(sheet, 200);
    touch(sheet, "touchmove", 220, 100, 600, 2);
    act(() => { vi.runAllTimers(); });

    expect(sheet.style.transform).toBe("");
    expect(screen.getByTestId("overlay").style.opacity).toBe("");
    expect(sheet.hasAttribute(SWIPE_STATE_ATTRIBUTE)).toBe(false);

    touch(sheet, "touchend", 0, 0, 700, 2);
    touch(sheet, "touchend", 0, 0, 710);
    act(() => { vi.runAllTimers(); });
    expect(onDismiss).not.toHaveBeenCalled();
  });

  it("does not let a new touch cancel an accepted dismissal", () => {
    const onDismiss = vi.fn();
    render(<Harness onDismiss={onDismiss} />);
    const sheet = screen.getByTestId("sheet");

    drag(sheet, 200);
    touch(sheet, "touchend", 0, 0, 600);
    // Two taps during the slide-out: the second one must not clear the pending dismissal.
    touch(sheet, "touchstart", 10, 100, 650);
    touch(sheet, "touchend", 0, 0, 660);
    touch(sheet, "touchstart", 10, 100, 670);
    touch(sheet, "touchend", 0, 0, 680);
    act(() => { vi.runAllTimers(); });

    expect(onDismiss).toHaveBeenCalledTimes(1);
  });

  it("ignores a flick velocity that went stale before release", () => {
    const onDismiss = vi.fn();
    render(<Harness onDismiss={onDismiss} />);
    const sheet = screen.getByTestId("sheet");

    drag(sheet, 100, { duration: 50 });
    touch(sheet, "touchend", 0, 0, 1000);
    act(() => { vi.runAllTimers(); });

    expect(onDismiss).not.toHaveBeenCalled();
    expect(sheet.style.transform).toBe("");
  });

  it("restores instead of dismissing when the gesture is cancelled", () => {
    const onDismiss = vi.fn();
    render(<Harness onDismiss={onDismiss} />);
    const sheet = screen.getByTestId("sheet");

    drag(sheet, 300);
    touch(sheet, "touchcancel", 0, 0, 600);
    act(() => { vi.runAllTimers(); });

    expect(onDismiss).not.toHaveBeenCalled();
    expect(sheet.style.transform).toBe("");
    expect(sheet.hasAttribute(SWIPE_STATE_ATTRIBUTE)).toBe(false);
  });

  it("does nothing while disabled", () => {
    const onDismiss = vi.fn();
    render(<Harness onDismiss={onDismiss} enabled={false} />);
    const sheet = screen.getByTestId("sheet");

    drag(sheet, 300);
    touch(sheet, "touchend", 0, 0, 600);
    act(() => { vi.runAllTimers(); });

    expect(sheet.style.transform).toBe("");
    expect(onDismiss).not.toHaveBeenCalled();
  });

  it("ignores multi-touch gestures", () => {
    render(<Harness onDismiss={vi.fn()} />);
    const sheet = screen.getByTestId("sheet");
    const event = new Event("touchstart", { bubbles: true });
    Object.defineProperty(event, "touches", { value: { length: 2, item: () => ({ clientX: 0, clientY: 0 }) } });
    act(() => { sheet.dispatchEvent(event); });

    touch(sheet, "touchmove", 300, 100, 100);
    expect(sheet.style.transform).toBe("");
  });
});

describe("canScrollLeft", () => {
  it("is false at the root or when nothing is scrolled", () => {
    const root = document.createElement("div");
    const child = document.createElement("span");
    root.append(child);

    expect(canScrollLeft(child, root)).toBe(false);
  });
});
