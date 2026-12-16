// Temporary diagnostic for the iOS home-screen viewport (bottom band, status bar overlap).
// The installed PWA has no address bar, so it is toggled from the About page
// as well as by ?debug=viewport (and turned off by ?debug=off).

import type { CSSProperties } from "react";

const STORAGE_KEY = "gardarr_viewport_debug";
const CHANGE_EVENT = "gardarr:viewport-debug";

// Same-page source of truth; localStorage only carries it across reloads and can be unavailable.
let enabledSnapshot: boolean | null = null;

export function isViewportDebugEnabled(): boolean {
  if (enabledSnapshot === null) {
    try {
      enabledSnapshot = window.localStorage.getItem(STORAGE_KEY) === "1";
    } catch {
      enabledSnapshot = false;
    }
  }
  return enabledSnapshot;
}

export function setViewportDebugEnabled(enabled: boolean): void {
  enabledSnapshot = enabled;
  try {
    if (enabled) {
      window.localStorage.setItem(STORAGE_KEY, "1");
    } else {
      window.localStorage.removeItem(STORAGE_KEY);
    }
  } catch {
    // Storage can be unavailable (private mode); the snapshot keeps this page consistent.
  }
  window.dispatchEvent(new CustomEvent<boolean>(CHANGE_EVENT, { detail: enabled }));
}

/** Applies ?debug=viewport or ?debug=off from a location search string. */
export function syncViewportDebugFromSearch(search: string): void {
  const value = new URLSearchParams(search).get("debug");
  if (value === "viewport") {
    setViewportDebugEnabled(true);
  } else if (value === "off") {
    setViewportDebugEnabled(false);
  }
}

export function subscribeViewportDebug(listener: (enabled: boolean) => void): () => void {
  const handleChange = (event: Event) => {
    listener(event instanceof CustomEvent && event.detail === true);
  };
  window.addEventListener(CHANGE_EVENT, handleChange);
  return () => { window.removeEventListener(CHANGE_EVENT, handleChange); };
}

/** Full-height fixed stripes: where each one ends shows how tall iOS makes that kind of box. */
export const VIEWPORT_STRIPES = [
  { key: "inset0", label: "I", color: "#ef4444", style: { top: 0, bottom: 0 } },
  { key: "100vh", label: "V", color: "#f97316", style: { top: 0, height: "100vh" } },
  { key: "100dvh", label: "D", color: "#eab308", style: { top: 0, height: "100dvh" } },
  { key: "100lvh", label: "L", color: "#22c55e", style: { top: 0, height: "100lvh" } },
  { key: "100svh", label: "S", color: "#06b6d4", style: { top: 0, height: "100svh" } },
] as const satisfies readonly { key: string; label: string; color: string; style: CSSProperties }[];

export const CANVAS_COLOR = "#ff00ff";

export type Metrics = [label: string, value: string][];

function px(value: number): string {
  return String(Math.round(value * 10) / 10);
}

function rectOf(element: Element | null): string {
  if (!element) return "-";
  const rect = element.getBoundingClientRect();
  return `top ${px(rect.top)} h ${px(rect.height)} bottom ${px(rect.bottom)}`;
}

export function collectViewportMetrics(stripes: Map<string, Element>, insetProbe: Element | null): Metrics {
  const viewport = window.visualViewport;
  const insets = insetProbe ? window.getComputedStyle(insetProbe) : null;
  const standalone = (navigator as Navigator & { standalone?: boolean }).standalone;
  const displayStandalone = typeof window.matchMedia === "function"
    && window.matchMedia("(display-mode: standalone)").matches;

  const metrics: Metrics = [
    ["standalone", `${String(standalone ?? "n/a")} / display-mode ${String(displayStandalone)}`],
    ["screen", `${px(window.screen.width)}x${px(window.screen.height)} avail ${px(window.screen.availHeight)} dpr ${px(window.devicePixelRatio)}`],
    ["inner", `${px(window.innerWidth)}x${px(window.innerHeight)} outer ${px(window.outerHeight)}`],
    ["docEl.client", `${px(document.documentElement.clientWidth)}x${px(document.documentElement.clientHeight)}`],
    ["visualViewport", viewport
      ? `${px(viewport.width)}x${px(viewport.height)} offTop ${px(viewport.offsetTop)} pageTop ${px(viewport.pageTop)} scale ${px(viewport.scale)}`
      : "n/a"],
    ["safe-area t/r/b/l", insets
      ? `${insets.paddingTop} ${insets.paddingRight} ${insets.paddingBottom} ${insets.paddingLeft}`
      : "-"],
  ];

  for (const stripe of VIEWPORT_STRIPES) {
    const element = stripes.get(stripe.key);
    metrics.push([`${stripe.label} ${stripe.key}`, element ? px(element.getBoundingClientRect().height) : "-"]);
  }

  metrics.push(
    ["html", rectOf(document.documentElement)],
    ["body", rectOf(document.body)],
    ["#root", rectOf(document.getElementById("root"))],
    ["ua", navigator.userAgent],
  );
  return metrics;
}

export function formatMetrics(metrics: Metrics): string {
  return metrics.map(([label, value]) => `${label}: ${value}`).join("\n");
}

/** Copies text, or returns false when the Clipboard API is missing (insecure origin) or refuses. */
export async function copyText(text: string): Promise<boolean> {
  try {
    if (typeof navigator.clipboard?.writeText !== "function") {
      return false;
    }
    await navigator.clipboard.writeText(text);
    return true;
  } catch {
    return false;
  }
}
