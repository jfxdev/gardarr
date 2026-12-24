import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { IssuesSection } from "../IssuesSection";
import type { IssueSettings, TorrentIssue, TorrentIssueList } from "@/types/cleanup";

vi.mock("sonner", () => ({
  toast: { success: vi.fn(), error: vi.fn() },
}));

// A stable reference: IssuesSection memoizes its loader on [t]
function translate(key: string, opts?: Record<string, unknown>) {
  if (typeof opts?.action === "string") return `${key}:${opts.action}`;
  if (typeof opts?.count === "number") return `${key}:${String(opts.count)}`;
  if (typeof opts?.reason === "string") return `${key}:${opts.reason}`;
  return key;
}

vi.mock("react-i18next", () => ({
  useTranslation: () => ({ t: translate }),
}));

vi.mock("@/components/ui/dialog", () => ({
  Dialog: ({ children, open }: { children: React.ReactNode; open: boolean }) => (open ? <div>{children}</div> : null),
  DialogContent: ({ children }: { children: React.ReactNode }) => <div>{children}</div>,
  DialogHeader: ({ children }: { children: React.ReactNode }) => <div>{children}</div>,
  DialogTitle: ({ children }: { children: React.ReactNode }) => <div>{children}</div>,
  DialogDescription: ({ children }: { children: React.ReactNode }) => <div>{children}</div>,
  DialogFooter: ({ children }: { children: React.ReactNode }) => <div>{children}</div>,
}));

const cleanupMock = vi.hoisted(() => ({ listIssues: vi.fn(), saveIssueSettings: vi.fn() }));
const torrentsMock = vi.hoisted(() => ({ bulkTaskAction: vi.fn() }));
const trackersMock = vi.hoisted(() => ({ reinforce: vi.fn() }));

vi.mock("@/services/cleanup", () => ({ cleanupService: cleanupMock }));
vi.mock("@/services/torrents", () => ({ torrentService: torrentsMock }));
vi.mock("@/services/trackers", () => ({ trackerService: trackersMock }));

const settings: IssueSettings = {
  enabled: true, auto_tag: true, stalled_days: 3, no_sources_days: 2, unregistered_hours: 1,
  stalled_action: "none", unregistered_action: "none", missing_files_action: "none", no_sources_action: "none",
};

function issue(overrides: Partial<TorrentIssue> = {}): TorrentIssue {
  return {
    worker_id: "w1", worker_name: "Seedbox", hash: "abc", name: "Ubuntu ISO", reason: "unregistered", tag: "issue:unregistered",
    detail: "tracker.example: Unregistered torrent", since: "2026-12-20T00:00:00Z", confirmed_at: "2026-12-20T01:00:00Z",
    suggested: ["remove", "reannounce"], ...overrides,
  };
}

function list(issues: TorrentIssue[]): TorrentIssueList {
  return { enabled: true, issues, counts: { unregistered: issues.length } };
}

async function toastMock() {
  return (await import("sonner")).toast;
}

describe("IssuesSection", () => {
  const onSettingsChanged = vi.fn();

  beforeEach(() => {
    vi.clearAllMocks();
    vi.mocked(cleanupMock.listIssues).mockResolvedValue({ data: list([issue()]) });
    vi.mocked(cleanupMock.saveIssueSettings).mockResolvedValue({ data: settings });
    vi.mocked(torrentsMock.bulkTaskAction).mockResolvedValue({ data: { succeeded: 1, failed: {} } });
  });

  it("says the detector is off and lists nothing", async () => {
    render(<IssuesSection settings={{ ...settings, enabled: false }} onSettingsChanged={onSettingsChanged} />);

    expect(screen.getByText("settings.cleanup.issues.disabled")).toBeInTheDocument();
    expect(screen.queryByText("Ubuntu ISO")).not.toBeInTheDocument();
  });

  it("lists the confirmed issues with their counts and tag", async () => {
    render(<IssuesSection settings={settings} onSettingsChanged={onSettingsChanged} />);

    expect(await screen.findByText("Ubuntu ISO")).toBeInTheDocument();
    expect(screen.getByText("issue:unregistered")).toBeInTheDocument();
    expect(screen.getByText(/tracker\.example: Unregistered torrent/)).toBeInTheDocument();
    expect(screen.getByText(/settings\.cleanup\.issues\.reasons\.unregistered: 1/)).toBeInTheDocument();
    expect(screen.getByText(/settings\.cleanup\.issues\.reasons\.stalled: 0/)).toBeInTheDocument();
  });

  it("says when nothing is wrong", async () => {
    vi.mocked(cleanupMock.listIssues).mockResolvedValue({ data: list([]) });
    render(<IssuesSection settings={settings} onSettingsChanged={onSettingsChanged} />);

    expect(await screen.findByText("settings.cleanup.issues.none")).toBeInTheDocument();
  });

  it("runs a gentle suggestion at once", async () => {
    render(<IssuesSection settings={settings} onSettingsChanged={onSettingsChanged} />);
    fireEvent.click(await screen.findByRole("button", { name: "settings.cleanup.issues.actions.reannounce" }));

    await waitFor(() => { expect(torrentsMock.bulkTaskAction).toHaveBeenCalledWith("force_reannounce", [{ worker_id: "w1", hash: "abc" }], undefined); });
    expect((await toastMock()).success).toHaveBeenCalledWith("settings.cleanup.issues.actionDone:settings.cleanup.issues.actions.reannounce");
    await waitFor(() => { expect(cleanupMock.listIssues).toHaveBeenCalledTimes(2); });
  });

  describe("reinforcing trackers", () => {
    const stalled = issue({ reason: "stalled", tag: "issue:stalled", suggested: ["reinforce_trackers"] });
    const reinforceName = "settings.cleanup.issues.actions.reinforce_trackers";

    async function clickReinforce() {
      vi.mocked(cleanupMock.listIssues).mockResolvedValue({ data: list([stalled]) });
      render(<IssuesSection settings={settings} onSettingsChanged={onSettingsChanged} />);
      fireEvent.click(await screen.findByRole("button", { name: reinforceName }));
    }

    it("adds the public trackers through the tracker feature, without asking twice", async () => {
      vi.mocked(trackersMock.reinforce).mockResolvedValue({ data: { dry_run: false, matched: 1, counts: { applied: 1 }, results: [{ worker_id: "w1", hash: "abc", status: "applied" }] } });
      await clickReinforce();

      await waitFor(() => { expect(trackersMock.reinforce).toHaveBeenCalledWith({ items: [{ worker_id: "w1", hash: "abc" }] }); });
      expect((await toastMock()).success).toHaveBeenCalled();
      expect(torrentsMock.bulkTaskAction).not.toHaveBeenCalled();
    });

    it("says why a private torrent was left alone", async () => {
      vi.mocked(trackersMock.reinforce).mockResolvedValue({ data: { dry_run: false, matched: 1, counts: { skipped: 1 }, results: [{ worker_id: "w1", hash: "abc", status: "skipped", reason: "private" }] } });
      await clickReinforce();

      await waitFor(async () => { expect((await toastMock()).error).toHaveBeenCalledWith("settings.cleanup.issues.reinforce.skipped:trackers.batch.reason.private"); });
    });

    it.each([
      ["a torrent that already has them", { status: "unchanged" }, "settings.cleanup.issues.reinforce.unchanged"],
      ["a failure", { status: "failed", reason: "worker refused" }, "worker refused"],
    ])("reports %s", async (_name, outcome, message) => {
      vi.mocked(trackersMock.reinforce).mockResolvedValue({ data: { dry_run: false, matched: 1, counts: {}, results: [{ worker_id: "w1", hash: "abc", ...outcome }] } });
      await clickReinforce();

      await waitFor(async () => { expect((await toastMock()).error).toHaveBeenCalledWith(expect.stringContaining(message)); });
    });

    it("reports an API error and an empty answer", async () => {
      vi.mocked(trackersMock.reinforce).mockResolvedValue({ error: "list unavailable" });
      await clickReinforce();
      await waitFor(async () => { expect((await toastMock()).error).toHaveBeenCalledWith("list unavailable"); });

      vi.mocked(trackersMock.reinforce).mockResolvedValue({ data: { dry_run: false, matched: 0, counts: {}, results: [] } });
      fireEvent.click(screen.getByRole("button", { name: reinforceName }));
      await waitFor(async () => { expect((await toastMock()).error).toHaveBeenCalledWith("settings.cleanup.issues.reinforceNothing"); });
    });
  });

  it("asks twice before removing a torrent", async () => {
    render(<IssuesSection settings={settings} onSettingsChanged={onSettingsChanged} />);
    fireEvent.click(await screen.findByRole("button", { name: "settings.cleanup.issues.actions.remove" }));

    expect(torrentsMock.bulkTaskAction).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole("button", { name: "settings.cleanup.issues.confirm:settings.cleanup.issues.actions.remove" }));

    await waitFor(() => { expect(torrentsMock.bulkTaskAction).toHaveBeenCalledWith("delete", [{ worker_id: "w1", hash: "abc" }], { purge: false }); });
  });

  it("removes with files only after the second click too", async () => {
    vi.mocked(cleanupMock.listIssues).mockResolvedValue({ data: list([issue({ suggested: ["remove_with_files"] })]) });
    render(<IssuesSection settings={settings} onSettingsChanged={onSettingsChanged} />);
    fireEvent.click(await screen.findByRole("button", { name: "settings.cleanup.issues.actions.remove_with_files" }));
    fireEvent.click(screen.getByRole("button", { name: "settings.cleanup.issues.confirm:settings.cleanup.issues.actions.remove_with_files" }));

    await waitFor(() => { expect(torrentsMock.bulkTaskAction).toHaveBeenCalledWith("delete", expect.anything(), { purge: true }); });
  });

  it("reports a worker that refused the action", async () => {
    vi.mocked(torrentsMock.bulkTaskAction).mockResolvedValue({ data: { succeeded: 0, failed: { w1: "worker refused" } } });
    render(<IssuesSection settings={settings} onSettingsChanged={onSettingsChanged} />);
    fireEvent.click(await screen.findByRole("button", { name: "settings.cleanup.issues.actions.reannounce" }));

    await waitFor(async () => { expect((await toastMock()).error).toHaveBeenCalledWith("worker refused"); });
  });

  it("reports an API error", async () => {
    vi.mocked(torrentsMock.bulkTaskAction).mockResolvedValue({ error: "boom" });
    render(<IssuesSection settings={settings} onSettingsChanged={onSettingsChanged} />);
    fireEvent.click(await screen.findByRole("button", { name: "settings.cleanup.issues.actions.reannounce" }));

    await waitFor(async () => { expect((await toastMock()).error).toHaveBeenCalledWith("boom"); });
  });

  it("notes that a rule already ran and caps a long list", async () => {
    const many = Array.from({ length: 52 }, (_, index) => issue({ hash: `h${String(index)}`, name: `Torrent ${String(index)}`, actioned_at: index === 0 ? "2026-12-21T00:00:00Z" : undefined }));
    vi.mocked(cleanupMock.listIssues).mockResolvedValue({ data: list(many) });
    render(<IssuesSection settings={settings} onSettingsChanged={onSettingsChanged} />);

    expect(await screen.findByText("Torrent 0")).toBeInTheDocument();
    expect(screen.getByText("settings.cleanup.issues.ruleRan")).toBeInTheDocument();
    expect(screen.queryByText("Torrent 51")).not.toBeInTheDocument();
    expect(screen.getByText("settings.cleanup.issues.more:2")).toBeInTheDocument();
  });

  it("reports a list that cannot be loaded", async () => {
    vi.mocked(cleanupMock.listIssues).mockResolvedValue({ error: "boom" });
    render(<IssuesSection settings={settings} onSettingsChanged={onSettingsChanged} />);

    await waitFor(async () => { expect((await toastMock()).error).toHaveBeenCalledWith("settings.cleanup.issues.loadError"); });
  });

  it("tries the load again from the retry button", async () => {
    vi.mocked(cleanupMock.listIssues).mockResolvedValueOnce({ error: "boom" });
    render(<IssuesSection settings={settings} onSettingsChanged={onSettingsChanged} />);

    fireEvent.click(await screen.findByRole("button", { name: "settings.cleanup.issues.retry" }));

    expect(await screen.findByText("Ubuntu ISO")).toBeInTheDocument();
    expect(cleanupMock.listIssues).toHaveBeenCalledTimes(2);
    expect(screen.queryByRole("button", { name: "settings.cleanup.issues.retry" })).not.toBeInTheDocument();
  });

  it("refreshes the list on demand", async () => {
    render(<IssuesSection settings={settings} onSettingsChanged={onSettingsChanged} />);
    expect(await screen.findByText("Ubuntu ISO")).toBeInTheDocument();
    vi.mocked(cleanupMock.listIssues).mockResolvedValue({ data: list([issue({ hash: "def", name: "Debian ISO" })]) });

    fireEvent.click(screen.getByRole("button", { name: "settings.cleanup.issues.refresh" }));

    expect(await screen.findByText("Debian ISO")).toBeInTheDocument();
    expect(screen.queryByText("Ubuntu ISO")).not.toBeInTheDocument();
  });

  it("has no refresh button while the detector is off", () => {
    render(<IssuesSection settings={{ ...settings, enabled: false }} onSettingsChanged={onSettingsChanged} />);

    expect(screen.queryByRole("button", { name: "settings.cleanup.issues.refresh" })).not.toBeInTheDocument();
  });

  describe("settings dialog", () => {
    async function openDialog() {
      render(<IssuesSection settings={settings} onSettingsChanged={onSettingsChanged} />);
      fireEvent.click(await screen.findByRole("button", { name: "settings.cleanup.issues.configure" }));
    }

    function clickSave() {
      const buttons = screen.getAllByRole("button", { name: "common.save" });
      fireEvent.click(buttons[buttons.length - 1]);
    }

    it("saves the thresholds, the tagging switch and the action rules", async () => {
      await openDialog();
      expect(screen.getByLabelText("settings.cleanup.issues.stalledDays")).toHaveValue(3);

      fireEvent.change(screen.getByLabelText("settings.cleanup.issues.stalledDays"), { target: { value: "7" } });
      fireEvent.change(screen.getByLabelText("settings.cleanup.issues.unregisteredHours"), { target: { value: "0" } });
      fireEvent.click(screen.getByLabelText("settings.cleanup.issues.autoTag"));
      fireEvent.change(screen.getByLabelText("settings.cleanup.issues.reasons.missing_files"), { target: { value: "recheck" } });
      clickSave();

      await waitFor(() => {
        expect(cleanupMock.saveIssueSettings).toHaveBeenCalledWith({
          enabled: true, auto_tag: false, stalled_days: 7, no_sources_days: 2, unregistered_hours: 0,
          stalled_action: "none", unregistered_action: "none", missing_files_action: "recheck", no_sources_action: "none",
        });
      });
      expect((await toastMock()).success).toHaveBeenCalledWith("settings.cleanup.issues.saved");
      expect(onSettingsChanged).toHaveBeenCalled();
    });

    it("warns about a removal rule", async () => {
      await openDialog();
      expect(screen.queryByText("settings.cleanup.issues.removeWarning")).not.toBeInTheDocument();
      fireEvent.change(screen.getByLabelText("settings.cleanup.issues.reasons.unregistered"), { target: { value: "remove" } });

      expect(screen.getByText("settings.cleanup.issues.removeWarning")).toBeInTheDocument();
    });

    it.each([
      ["stalledDays", "0"],
      ["noSourcesDays", "400"],
      ["unregisteredHours", ""],
      ["unregisteredHours", "721"],
      ["stalledDays", "1.5"],
    ])("refuses %s of %s", async (field, value) => {
      await openDialog();
      fireEvent.change(screen.getByLabelText(`settings.cleanup.issues.${field}`), { target: { value } });
      clickSave();

      expect((await toastMock()).error).toHaveBeenCalledWith("settings.cleanup.issues.invalid");
      expect(cleanupMock.saveIssueSettings).not.toHaveBeenCalled();
    });

    it("reports a refused save and stays open", async () => {
      vi.mocked(cleanupMock.saveIssueSettings).mockResolvedValue({ error: "invalid cleanup configuration" });
      await openDialog();
      clickSave();

      await waitFor(async () => { expect((await toastMock()).error).toHaveBeenCalledWith("invalid cleanup configuration"); });
      expect(onSettingsChanged).not.toHaveBeenCalled();
      expect(screen.getByLabelText("settings.cleanup.issues.stalledDays")).toBeInTheDocument();
    });
  });
});
