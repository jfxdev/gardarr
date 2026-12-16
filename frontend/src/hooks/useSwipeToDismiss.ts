import { useCallback, useEffect, useRef, useState, type RefCallback } from "react";

interface UseSwipeToDismissOptions {
  enabled: boolean;
  onDismiss: () => void;
  /** Fraction of the element width past which releasing dismisses it. */
  threshold?: number;
  /** Release speed (px/ms) that dismisses even before the threshold. */
  velocityThreshold?: number;
}

type GestureState = "idle" | "pending" | "dragging" | "dismissing";

/** Movement (px) needed before the gesture picks an axis. */
const AXIS_LOCK_DISTANCE = 10;
/** Shortest drag (px) a fast flick needs to dismiss. */
const MIN_FLICK_DISTANCE = 40;
const SETTLE_MS = 220;
/** A release this long after the last move is a hold, not a flick. */
const VELOCITY_MAX_AGE_MS = 100;
const EASING = "cubic-bezier(0.32, 0.72, 0, 1)";
const IGNORED_TARGETS = "input, textarea, select, [contenteditable=''], [contenteditable='true'], [role='slider'], [data-swipe-ignore]";

export const SWIPE_STATE_ATTRIBUTE = "data-swipe-state";

/** True when an element between target and root can still scroll left, so a rightward swipe belongs to it. */
export function canScrollLeft(target: Element, root: Element): boolean {
  let node: Element | null = target;
  while (node && node !== root) {
    if (node instanceof HTMLElement && node.scrollLeft > 0) {
      const { overflowX } = window.getComputedStyle(node);
      if (overflowX === "auto" || overflowX === "scroll") {
        return true;
      }
    }
    node = node.parentElement;
  }
  return false;
}

function findOverlay(element: HTMLElement): HTMLElement | null {
  let sibling = element.previousElementSibling;
  while (sibling) {
    if (sibling instanceof HTMLElement && sibling.dataset.slot === "sheet-overlay") {
      return sibling;
    }
    sibling = sibling.previousElementSibling;
  }
  return null;
}

function prefersReducedMotion(): boolean {
  return typeof window.matchMedia === "function"
    && window.matchMedia("(prefers-reduced-motion: reduce)").matches;
}

/**
 * Lets a right-side sheet be dragged to the right and released to close it.
 * The element follows the finger, its overlay fades, and the element carries
 * data-swipe-state="dragging" | "armed" so the UI can show that releasing will close it.
 */
export function useSwipeToDismiss<T extends HTMLElement>({
  enabled,
  onDismiss,
  threshold = 0.35,
  velocityThreshold = 0.5,
}: UseSwipeToDismissOptions): RefCallback<T> {
  const [element, setElement] = useState<T | null>(null);
  const onDismissRef = useRef(onDismiss);
  onDismissRef.current = onDismiss;

  useEffect(() => {
    if (!enabled || !element) {
      return;
    }

    let state: GestureState = "idle";
    let startX = 0;
    let startY = 0;
    let offset = 0;
    let width = 0;
    let lastX = 0;
    let lastTime = 0;
    let velocity = 0;
    let overlay: HTMLElement | null = null;
    let settleTimer: number | undefined;

    const setSwipeState = (value: "dragging" | "armed" | null) => {
      if (value) {
        element.setAttribute(SWIPE_STATE_ATTRIBUTE, value);
      } else {
        element.removeAttribute(SWIPE_STATE_ATTRIBUTE);
      }
    };

    const applyOffset = (value: number, transition: string) => {
      element.style.transition = transition;
      element.style.transform = value > 0 ? `translate3d(${String(value)}px, 0, 0)` : "";
      if (overlay) {
        overlay.style.transition = transition.replace("transform", "opacity");
        overlay.style.opacity = value > 0 ? String(Math.max(0, 1 - value / width)) : "";
      }
    };

    const reset = () => {
      state = "idle";
      offset = 0;
      velocity = 0;
    };

    const settleTransition = () => (prefersReducedMotion() ? "none" : `transform ${String(SETTLE_MS)}ms ${EASING}`);

    /** Slides the sheet back into place without closing it. */
    const restore = () => {
      const wasDragging = state === "dragging";
      reset();
      if (!wasDragging) {
        return;
      }
      setSwipeState(null);
      applyOffset(0, settleTransition());
      settleTimer = window.setTimeout(() => {
        element.style.transition = "";
        if (overlay) {
          overlay.style.transition = "";
        }
      }, SETTLE_MS);
    };

    const handleTouchStart = (event: TouchEvent) => {
      if (state === "dismissing") {
        return;
      }
      const touch = event.touches.item(0);
      const target = event.target;
      if (event.touches.length !== 1 || !touch || !(target instanceof Element)
        || target.closest(IGNORED_TARGETS) || canScrollLeft(target, element)) {
        restore();
        return;
      }

      window.clearTimeout(settleTimer);
      state = "pending";
      startX = touch.clientX;
      startY = touch.clientY;
      lastX = touch.clientX;
      lastTime = event.timeStamp;
      offset = 0;
      velocity = 0;
    };

    const handleTouchMove = (event: TouchEvent) => {
      if (state !== "pending" && state !== "dragging") {
        return;
      }
      const touch = event.touches.item(0);
      if (event.touches.length !== 1 || !touch) {
        restore();
        return;
      }

      const dx = touch.clientX - startX;
      const dy = touch.clientY - startY;

      if (state === "pending") {
        if (Math.abs(dx) < AXIS_LOCK_DISTANCE && Math.abs(dy) < AXIS_LOCK_DISTANCE) {
          return;
        }
        if (dx <= 0 || Math.abs(dx) < Math.abs(dy) * 1.2) {
          state = "idle";
          return;
        }
        state = "dragging";
        width = element.getBoundingClientRect().width || window.innerWidth;
        overlay = findOverlay(element);
        setSwipeState("dragging");
      }

      if (event.cancelable) {
        event.preventDefault();
      }

      const elapsed = event.timeStamp - lastTime;
      if (elapsed > 0) {
        velocity = (touch.clientX - lastX) / elapsed;
      }
      lastX = touch.clientX;
      lastTime = event.timeStamp;

      offset = Math.max(0, dx);
      applyOffset(offset, "none");
      setSwipeState(offset >= width * threshold ? "armed" : "dragging");
    };

    const handleTouchEnd = (event: TouchEvent) => {
      if (state === "dismissing") {
        return;
      }
      if (state !== "dragging" || event.touches.length > 0) {
        restore();
        return;
      }

      const recentVelocity = event.timeStamp - lastTime <= VELOCITY_MAX_AGE_MS ? velocity : 0;
      const shouldDismiss = offset >= width * threshold
        || (recentVelocity >= velocityThreshold && offset >= MIN_FLICK_DISTANCE);
      if (!shouldDismiss) {
        restore();
        return;
      }

      // Ignore new touches until the sheet is gone, so nothing cancels an accepted dismissal.
      const transition = settleTransition();
      reset();
      state = "dismissing";
      setSwipeState(null);
      applyOffset(width, transition);
      settleTimer = window.setTimeout(() => { onDismissRef.current(); }, transition === "none" ? 0 : SETTLE_MS);
    };

    // An interrupted gesture (incoming call, system gesture) never closes the sheet.
    const handleTouchCancel = () => {
      if (state !== "dismissing") {
        restore();
      }
    };

    element.addEventListener("touchstart", handleTouchStart, { passive: true });
    element.addEventListener("touchmove", handleTouchMove, { passive: false });
    element.addEventListener("touchend", handleTouchEnd);
    element.addEventListener("touchcancel", handleTouchCancel);

    return () => {
      window.clearTimeout(settleTimer);
      element.removeEventListener("touchstart", handleTouchStart);
      element.removeEventListener("touchmove", handleTouchMove);
      element.removeEventListener("touchend", handleTouchEnd);
      element.removeEventListener("touchcancel", handleTouchCancel);
      setSwipeState(null);
    };
  }, [enabled, element, threshold, velocityThreshold]);

  return useCallback((node: T | null) => { setElement(node); }, []);
}
