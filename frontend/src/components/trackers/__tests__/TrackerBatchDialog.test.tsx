import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { TrackerBatchDialog } from "../TrackerBatchDialog";
import type { TrackerBatchResult } from "@/types/tracker";

function translate(key: string, opts?: Record<string, unknown>) {
  if (typeof opts?.count === "number") return `${key}(${opts.count})`;
  return key;
}
vi.mock("react-i18next", () => ({ useTranslation: () => ({ t: translate }) }));

vi.mock("@/components/ui/dialog", () => ({
  Dialog: ({ children, open }: { children: React.ReactNode; open: boolean }) => (open ? <div>{children}</div> : null),
  DialogContent: ({ children }: { children: React.ReactNode }) => <div>{children}</div>,
  DialogHeader: ({ children }: { children: React.ReactNode }) => <div>{children}</div>,
  DialogTitle: ({ children }: { children: React.ReactNode }) => <div>{children}</div>,
  DialogDescription: ({ children }: { children: React.ReactNode }) => <div>{children}</div>,
  DialogFooter: ({ children }: { children: React.ReactNode }) => <div>{children}</div>,
}));

const preview: TrackerBatchResult = {
  dry_run: true,
  matched: 3,
  counts: { would_apply: 1, skipped: 1, unchanged: 1 },
  skipped_private: 2,
  results: [
    { worker_id: "w1", hash: "a", name: "Public ISO", status: "would_apply", urls: ["udp://t.example:1"] },
    { worker_id: "w1", hash: "b", name: "Private ISO", status: "skipped", reason: "private" },
    { worker_id: "w1", hash: "c", name: "Done ISO", status: "unchanged" },
  ],
};

const runMock = vi.fn();

function renderDialog(props: Partial<React.ComponentProps<typeof TrackerBatchDialog>> = {}) {
  const onClose = vi.fn();
  const onApplied = vi.fn();
  render(
    <TrackerBatchDialog
      open
      title="title"
      applyLabel="apply"
      run={runMock}
      onClose={onClose}
      onApplied={onApplied}
      {...props}
    />,
  );
  return { onClose, onApplied };
}

describe("TrackerBatchDialog", () => {
  beforeEach(() => {
    runMock.mockReset();
  });

  it("previews with a dry run and lists what would change", async () => {
    runMock.mockResolvedValue({ data: preview });
    renderDialog();

    expect(await screen.findByText("trackers.batch.previewTitle")).toBeInTheDocument();
    expect(runMock).toHaveBeenCalledWith(true);
    expect(screen.getByText("Public ISO")).toBeInTheDocument();
    expect(screen.getByText(/Private ISO/)).toBeInTheDocument();
    expect(screen.getByText(/trackers.batch.reason.private/)).toBeInTheDocument();
    expect(screen.queryByText("Done ISO")).not.toBeInTheDocument();
    expect(screen.getByText("trackers.batch.skippedPrivate")).toBeInTheDocument();
  });

  it("applies for real after the preview and reports the result", async () => {
    runMock.mockResolvedValueOnce({ data: preview });
    runMock.mockResolvedValueOnce({ data: { ...preview, dry_run: false, counts: { applied: 1 } } });
    const { onApplied } = renderDialog();

    fireEvent.click(await screen.findByRole("button", { name: "apply" }));

    await waitFor(() => { expect(onApplied).toHaveBeenCalled(); });
    expect(runMock).toHaveBeenLastCalledWith(false);
    expect(screen.getByText("trackers.batch.appliedTitle")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "apply" })).not.toBeInTheDocument();
  });

  it("cannot apply when the preview changes nothing", async () => {
    runMock.mockResolvedValue({ data: { dry_run: true, matched: 0, counts: {}, results: [] } });
    renderDialog();

    expect(await screen.findByText("trackers.batch.nothingMatched")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "apply" })).toBeDisabled();
  });

  it("shows a failed preview and a failed apply", async () => {
    runMock.mockResolvedValueOnce({ error: "list unavailable" });
    renderDialog();
    expect(await screen.findByText("list unavailable")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "apply" })).toBeDisabled();
  });

  it("keeps the preview when applying fails", async () => {
    runMock.mockResolvedValueOnce({ data: preview });
    runMock.mockRejectedValueOnce(new Error("network down"));
    const { onApplied } = renderDialog();

    fireEvent.click(await screen.findByRole("button", { name: "apply" }));

    expect(await screen.findByText("network down")).toBeInTheDocument();
    expect(onApplied).not.toHaveBeenCalled();
    expect(screen.getByText("trackers.batch.previewTitle")).toBeInTheDocument();
  });

  it("does nothing while closed and closes on cancel", async () => {
    const { onClose } = renderDialog({ open: false });
    expect(runMock).not.toHaveBeenCalled();
    expect(onClose).not.toHaveBeenCalled();
  });
});
