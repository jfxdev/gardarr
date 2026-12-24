import { useEffect, useRef, useState } from "react";
import { Loader2 } from "lucide-react";
import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import type { ApiResponse } from "@/lib/api";
import type { TrackerBatchResult, TrackerOutcomeStatus } from "@/types/tracker";

const MAX_LISTED = 50;

const STATUS_ORDER: TrackerOutcomeStatus[] = [
  "would_apply",
  "applied",
  "unchanged",
  "skipped",
  "not_found",
  "failed",
];

interface TrackerBatchDialogProps {
  open: boolean;
  title: string;
  description?: string;
  applyLabel: string;
  // Runs the batch; dryRun previews it without changing anything
  run: (dryRun: boolean) => Promise<ApiResponse<TrackerBatchResult>>;
  onClose: () => void;
  onApplied?: (result: TrackerBatchResult) => void;
}

// Previews a tracker batch with a dry run when it opens, then applies it when
// the user confirms.
export function TrackerBatchDialog({
  open,
  title,
  description,
  applyLabel,
  run,
  onClose,
  onApplied,
}: TrackerBatchDialogProps) {
  const { t } = useTranslation();
  const [result, setResult] = useState<TrackerBatchResult | null>(null);
  const [loading, setLoading] = useState(false);
  const [applying, setApplying] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [applied, setApplied] = useState(false);
  const runRef = useRef(run);
  runRef.current = run;

  useEffect(() => {
    if (!open) return;
    let cancelled = false;
    setResult(null);
    setError(null);
    setApplied(false);
    setLoading(true);
    runRef
      .current(true)
      .then((response) => {
        if (cancelled) return;
        if (response.error || !response.data) {
          setError(response.error ?? t("trackers.batch.error"));
        } else {
          setResult(response.data);
        }
      })
      .catch((err: unknown) => {
        if (!cancelled) setError(err instanceof Error ? err.message : t("trackers.batch.error"));
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [open, t]);

  const apply = async () => {
    setApplying(true);
    setError(null);
    try {
      const response = await run(false);
      if (response.error || !response.data) {
        setError(response.error ?? t("trackers.batch.error"));
        return;
      }
      setResult(response.data);
      setApplied(true);
      onApplied?.(response.data);
    } catch (err) {
      setError(err instanceof Error ? err.message : t("trackers.batch.error"));
    } finally {
      setApplying(false);
    }
  };

  const wouldApply = result?.counts.would_apply ?? 0;
  // Counts in display order, without the empty ones
  const countRows = result
    ? (() => {
        const counts = new Map(Object.entries(result.counts));
        return STATUS_ORDER.map((status) => ({ status, count: counts.get(status) ?? 0 })).filter((row) => row.count > 0);
      })()
    : [];
  const listed = (result?.results ?? []).filter((outcome) => outcome.status !== "unchanged");

  const reasonLabel = (reason?: string) => {
    if (!reason) return "";
    return t(`trackers.batch.reason.${reason}`, { defaultValue: reason });
  };

  return (
    <Dialog open={open} onOpenChange={(next) => { if (!next) onClose(); }}>
      <DialogContent className="max-w-lg">
        <DialogHeader>
          <DialogTitle>{title}</DialogTitle>
          {description && <DialogDescription>{description}</DialogDescription>}
        </DialogHeader>

        {loading && (
          <div className="flex items-center gap-2 py-4 text-sm text-muted-foreground">
            <Loader2 className="h-4 w-4 animate-spin" />
            {t("trackers.batch.previewing")}
          </div>
        )}

        {error && <p className="text-sm text-red-600 dark:text-red-400">{error}</p>}

        {result && (
          <div className="space-y-3 text-sm">
            <p className="font-medium">
              {applied ? t("trackers.batch.appliedTitle") : t("trackers.batch.previewTitle")}
            </p>
            <ul className="space-y-1">
              {countRows.map((row) => (
                <li key={row.status} className="flex justify-between gap-2">
                  <span>{t(`trackers.batch.status.${row.status}`)}</span>
                  <span className="font-mono">{row.count}</span>
                </li>
              ))}
              {(result.skipped_private ?? 0) > 0 && (
                <li className="flex justify-between gap-2">
                  <span>{t("trackers.batch.skippedPrivate")}</span>
                  <span className="font-mono">{result.skipped_private}</span>
                </li>
              )}
            </ul>
            {result.matched === 0 && (
              <p className="text-muted-foreground">{t("trackers.batch.nothingMatched")}</p>
            )}
            {result.worker_errors && Object.keys(result.worker_errors).length > 0 && (
              <p className="text-amber-600 dark:text-amber-400">
                {t("trackers.batch.workerErrors", { count: Object.keys(result.worker_errors).length })}
              </p>
            )}
            {listed.length > 0 && (
              <ul className="max-h-48 space-y-1 overflow-y-auto rounded-md border p-2 text-xs">
                {listed.slice(0, MAX_LISTED).map((outcome) => (
                  <li key={`${outcome.worker_id}:${outcome.hash}`} className="flex justify-between gap-2">
                    <span className="truncate">{outcome.name ?? outcome.hash}</span>
                    <span className="flex-shrink-0 text-muted-foreground">
                      {t(`trackers.batch.status.${outcome.status}`)}
                      {outcome.reason ? ` · ${reasonLabel(outcome.reason)}` : ""}
                    </span>
                  </li>
                ))}
                {listed.length > MAX_LISTED && (
                  <li className="text-muted-foreground">
                    {t("trackers.batch.more", { count: listed.length - MAX_LISTED })}
                  </li>
                )}
              </ul>
            )}
          </div>
        )}

        <DialogFooter>
          <Button variant="outline" onClick={onClose}>
            {applied ? t("trackers.batch.close") : t("trackers.batch.cancel")}
          </Button>
          {!applied && (
            <Button
              disabled={loading || applying || wouldApply === 0}
              onClick={() => { void apply(); }}
            >
              {applying && <Loader2 className="mr-2 h-4 w-4 animate-spin" />}
              {applyLabel}
            </Button>
          )}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
