import { useCallback, useEffect, useRef, useState } from "react";
import {
  CANVAS_COLOR,
  collectViewportMetrics,
  copyText,
  formatMetrics,
  isViewportDebugEnabled,
  setViewportDebugEnabled,
  subscribeViewportDebug,
  syncViewportDebugFromSearch,
  VIEWPORT_STRIPES,
  type Metrics,
} from "@/lib/viewportDebug";

export function ViewportDebugOverlay() {
  const [enabled, setEnabled] = useState(isViewportDebugEnabled);
  const [metrics, setMetrics] = useState<Metrics>([]);
  const [copyStatus, setCopyStatus] = useState<"idle" | "copied" | "failed">("idle");
  // Bumped whenever the panel closes, so a copy that finishes later cannot touch a reopened panel.
  const sessionRef = useRef(0);
  const stripesRef = useRef(new Map<string, Element>());
  const insetProbeRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    const unsubscribe = subscribeViewportDebug(setEnabled);
    syncViewportDebugFromSearch(window.location.search);
    return unsubscribe;
  }, []);

  const refresh = useCallback(() => {
    setMetrics(collectViewportMetrics(stripesRef.current, insetProbeRef.current));
  }, []);

  useEffect(() => {
    if (!enabled) return;

    // Paint the page canvas so a band that stays black is outside what WebKit draws.
    const root = document.documentElement;
    const previousBackground = root.style.backgroundColor;
    root.style.backgroundColor = CANVAS_COLOR;

    refresh();
    const viewport = window.visualViewport;
    window.addEventListener("resize", refresh);
    window.addEventListener("orientationchange", refresh);
    viewport?.addEventListener("resize", refresh);
    viewport?.addEventListener("scroll", refresh);
    const timer = window.setInterval(refresh, 1000);

    return () => {
      sessionRef.current += 1;
      setCopyStatus("idle");
      root.style.backgroundColor = previousBackground;
      window.removeEventListener("resize", refresh);
      window.removeEventListener("orientationchange", refresh);
      viewport?.removeEventListener("resize", refresh);
      viewport?.removeEventListener("scroll", refresh);
      window.clearInterval(timer);
    };
  }, [enabled, refresh]);

  if (!enabled) return null;

  const copy = () => {
    const session = sessionRef.current;
    void copyText(formatMetrics(metrics)).then((ok) => {
      if (session === sessionRef.current) {
        setCopyStatus(ok ? "copied" : "failed");
      }
    });
  };

  return (
    <div data-testid="viewport-debug" className="pointer-events-none fixed inset-0 z-[9999]">
      <div
        ref={insetProbeRef}
        aria-hidden="true"
        className="invisible fixed top-0 left-0 size-0"
        style={{
          paddingTop: "env(safe-area-inset-top)",
          paddingRight: "env(safe-area-inset-right)",
          paddingBottom: "env(safe-area-inset-bottom)",
          paddingLeft: "env(safe-area-inset-left)",
        }}
      />
      {VIEWPORT_STRIPES.map((stripe, index) => (
        <div
          key={stripe.key}
          ref={(node) => {
            if (node) stripesRef.current.set(stripe.key, node);
            else stripesRef.current.delete(stripe.key);
          }}
          aria-hidden="true"
          className="fixed w-3"
          style={{ ...stripe.style, right: `${String(index * 14)}px`, backgroundColor: stripe.color }}
        >
          <span className="absolute bottom-0 left-0 w-3 bg-black text-center font-mono text-[9px] leading-3 text-white">
            {stripe.label}
          </span>
        </div>
      ))}
      <div aria-hidden="true" className="fixed inset-x-0 h-0.5 bg-blue-500" style={{ top: "env(safe-area-inset-top)" }} />
      <div aria-hidden="true" className="fixed inset-x-0 h-0.5 bg-blue-500" style={{ bottom: "env(safe-area-inset-bottom)" }} />

      <div className="pointer-events-auto fixed top-1/2 left-2 max-w-[calc(100vw-6rem)] -translate-y-1/2 rounded-md border border-white/30 bg-black/85 p-2 font-mono text-[11px] leading-4 text-white shadow-lg">
        <dl className="space-y-0.5 select-text">
          {metrics.map(([label, value]) => (
            <div key={label} className="flex gap-2">
              <dt className="shrink-0 text-white/60">{label}</dt>
              <dd className="min-w-0 break-all">{value}</dd>
            </div>
          ))}
        </dl>
        <div className="mt-2 flex gap-2">
          <button type="button" className="rounded border border-white/40 px-2 py-1" onClick={copy}>
            {copyStatus === "copied" ? "Copied" : "Copy"}
          </button>
          <button type="button" className="rounded border border-white/40 px-2 py-1" onClick={() => { setViewportDebugEnabled(false); }}>
            Close
          </button>
        </div>
        {copyStatus === "failed" && (
          <p role="status" className="mt-1 text-amber-300">Clipboard unavailable here: take a screenshot or select the text.</p>
        )}
      </div>
    </div>
  );
}
