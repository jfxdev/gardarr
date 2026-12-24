import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { CleanupCard } from "../CleanupCard";
import type { CleanupConfig, CleanupPlan, IssueSettings } from "@/types/cleanup";

vi.mock("sonner", () => ({
  toast: { success: vi.fn(), error: vi.fn() },
}));

// A stable reference: CleanupCard memoizes its loader on [t]
function translate(key: string, opts?: Record<string, unknown>) {
  return typeof opts?.name === "string" ? `${key}:${opts.name}` : key;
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

const cleanupMock = vi.hoisted(() => ({
  getConfig: vi.fn(),
  simulate: vi.fn(),
  saveSettings: vi.fn(),
  setRule: vi.fn(),
  deleteRule: vi.fn(),
  setDiskGuard: vi.fn(),
  deleteDiskGuard: vi.fn(),
  listIssues: vi.fn(),
  saveIssueSettings: vi.fn(),
}));
const categoriesMock = vi.hoisted(() => ({ listCategories: vi.fn() }));
const workersMock = vi.hoisted(() => ({ listWorkersBasic: vi.fn() }));

vi.mock("@/services/cleanup", () => ({ cleanupService: cleanupMock }));
vi.mock("@/services/categories", () => ({ categoryService: categoriesMock }));
vi.mock("@/services/workers", () => ({ workerService: workersMock }));

vi.mock("@/services/torrents", () => ({ torrentService: { bulkTaskAction: vi.fn() } }));

const issueSettings: IssueSettings = {
  enabled: false, auto_tag: true, stalled_days: 3, no_sources_days: 2, unregistered_hours: 1,
  stalled_action: "none", unregistered_action: "none", missing_files_action: "none", no_sources_action: "none",
};

const emptyConfig: CleanupConfig = { settings: { protect_tags: ["keep"] }, rules: [], disk_guards: [], issues: issueSettings };

const configWithRule: CleanupConfig = {
  settings: { protect_tags: ["keep"] },
  rules: [{ uuid: "r1", scope: "default", enabled: false, min_ratio: 2, min_seed_minutes: 2880, condition: "any", action: "remove" }],
  disk_guards: [{ uuid: "g1", worker_id: "w1", enabled: true, min_free_gb: 5, resume_free_gb: 10, engaged: true, paused_count: 3 }],
  issues: issueSettings,
};

async function renderCard(config: CleanupConfig = emptyConfig) {
  vi.mocked(cleanupMock.getConfig).mockResolvedValue({ data: config });
  render(<CleanupCard />);
  await screen.findByText("settings.cleanup.rules.title");
}

/** The dialog renders after the page content, so its Save button is the last one */
function clickDialogSave() {
  const buttons = screen.getAllByRole("button", { name: "common.save" });
  fireEvent.click(buttons[buttons.length - 1]);
}

async function toastMock() {
  return (await import("sonner")).toast;
}

describe("CleanupCard", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    vi.mocked(categoriesMock.listCategories).mockResolvedValue({ data: [{ id: "c1", name: "Movies" }] });
    vi.mocked(workersMock.listWorkersBasic).mockResolvedValue({ data: [{ uuid: "w1", name: "Seedbox" }] });
    vi.mocked(cleanupMock.setRule).mockResolvedValue({ data: {} });
    vi.mocked(cleanupMock.deleteRule).mockResolvedValue({ data: null });
    vi.mocked(cleanupMock.saveSettings).mockResolvedValue({ data: {} });
    vi.mocked(cleanupMock.setDiskGuard).mockResolvedValue({ data: {} });
    vi.mocked(cleanupMock.deleteDiskGuard).mockResolvedValue({ data: null });
    vi.mocked(cleanupMock.listIssues).mockResolvedValue({ data: { enabled: false, issues: [], counts: {} } });
  });

  it("lists the default rule and every category", async () => {
    await renderCard();

    expect(screen.getByText("settings.cleanup.rule.defaultName")).toBeInTheDocument();
    expect(screen.getByText("settings.cleanup.rule.noDefault")).toBeInTheDocument();
    expect(screen.getByText("Movies")).toBeInTheDocument();
    expect(screen.getByText("settings.cleanup.rule.noRule")).toBeInTheDocument();
    expect(screen.getByText("Seedbox")).toBeInTheDocument();
    expect(screen.getByDisplayValue("keep")).toBeInTheDocument();
  });

  it("creates a category rule that starts disabled", async () => {
    await renderCard();
    fireEvent.click(screen.getAllByRole("button", { name: "settings.cleanup.rule.set" })[1]);

    expect(screen.getByText("settings.cleanup.rule.title:Movies")).toBeInTheDocument();
    fireEvent.change(screen.getByLabelText("settings.cleanup.rule.minRatio"), { target: { value: "2" } });
    fireEvent.click(screen.getByRole("button", { name: "settings.cleanup.actions.remove" }));
    clickDialogSave();

    await waitFor(() => {
      expect(cleanupMock.setRule).toHaveBeenCalledWith("c1", { enabled: false, min_ratio: 2, min_seed_minutes: 0, condition: "any", action: "remove" });
    });
    expect((await toastMock()).success).toHaveBeenCalledWith("settings.cleanup.rule.saved");
    await waitFor(() => { expect(cleanupMock.getConfig).toHaveBeenCalledTimes(2); });
  });

  it("asks for a goal and warns before deleting files", async () => {
    await renderCard();
    fireEvent.click(screen.getAllByRole("button", { name: "settings.cleanup.rule.set" })[0]);
    fireEvent.click(screen.getByRole("button", { name: "settings.cleanup.actions.remove_with_files" }));
    expect(screen.getByText("settings.cleanup.rule.deleteFilesWarning")).toBeInTheDocument();

    clickDialogSave();

    expect((await toastMock()).error).toHaveBeenCalledWith("settings.cleanup.rule.goalRequired");
    expect(cleanupMock.setRule).not.toHaveBeenCalled();
  });

  it("converts hours to minutes and offers the condition when both goals are set", async () => {
    await renderCard();
    fireEvent.click(screen.getAllByRole("button", { name: "settings.cleanup.rule.set" })[0]);
    fireEvent.change(screen.getByLabelText("settings.cleanup.rule.minRatio"), { target: { value: "1.5" } });
    expect(screen.queryByText("settings.cleanup.rule.condition")).not.toBeInTheDocument();
    fireEvent.change(screen.getByLabelText("settings.cleanup.rule.minSeedHours"), { target: { value: "48" } });
    fireEvent.click(screen.getByRole("button", { name: "settings.cleanup.conditions.all" }));
    fireEvent.click(screen.getByLabelText("settings.cleanup.rule.enabled"));
    clickDialogSave();

    await waitFor(() => {
      expect(cleanupMock.setRule).toHaveBeenCalledWith("default", { enabled: true, min_ratio: 1.5, min_seed_minutes: 2880, condition: "all", action: "pause" });
    });
  });

  it("reports a refused rule", async () => {
    vi.mocked(cleanupMock.setRule).mockResolvedValue({ error: "invalid cleanup configuration" });
    await renderCard();
    fireEvent.click(screen.getAllByRole("button", { name: "settings.cleanup.rule.set" })[0]);
    fireEvent.change(screen.getByLabelText("settings.cleanup.rule.minRatio"), { target: { value: "2" } });
    clickDialogSave();

    await waitFor(async () => { expect((await toastMock()).error).toHaveBeenCalledWith("invalid cleanup configuration"); });
  });

  it("shows an existing rule, toggles it and deletes it", async () => {
    await renderCard(configWithRule);
    expect(screen.getByText(/settings\.cleanup\.rule\.ratioShort ≥ 2/)).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "settings.cleanup.enable" }));
    await waitFor(() => { expect(cleanupMock.setRule).toHaveBeenCalledWith("default", { enabled: true }); });

    fireEvent.click(screen.getAllByRole("button", { name: "common.edit" })[0]);
    expect(screen.getByLabelText("settings.cleanup.rule.minRatio")).toHaveValue(2);
    expect(screen.getByLabelText("settings.cleanup.rule.minSeedHours")).toHaveValue(48);
    fireEvent.click(screen.getByRole("button", { name: "settings.cleanup.rule.delete" }));
    await waitFor(() => { expect(cleanupMock.deleteRule).toHaveBeenCalledWith("default"); });
  });

  it("saves the protection tags as a trimmed list", async () => {
    await renderCard();
    fireEvent.change(screen.getByLabelText("settings.cleanup.protection.tags"), { target: { value: " keep , archive,, " } });
    fireEvent.click(screen.getByRole("button", { name: "common.save" }));

    await waitFor(() => { expect(cleanupMock.saveSettings).toHaveBeenCalledWith(["keep", "archive"]); });
  });

  it("sets up a disk guard for a worker", async () => {
    await renderCard();
    fireEvent.click(screen.getByRole("button", { name: "settings.cleanup.guard.set" }));

    fireEvent.change(screen.getByLabelText("settings.cleanup.guard.minFree"), { target: { value: "10" } });
    fireEvent.change(screen.getByLabelText("settings.cleanup.guard.resumeFree"), { target: { value: "10" } });
    clickDialogSave();
    expect((await toastMock()).error).toHaveBeenCalledWith("settings.cleanup.guard.invalid");
    expect(cleanupMock.setDiskGuard).not.toHaveBeenCalled();

    fireEvent.change(screen.getByLabelText("settings.cleanup.guard.resumeFree"), { target: { value: "20" } });
    fireEvent.click(screen.getByLabelText("settings.cleanup.guard.enabled"));
    clickDialogSave();
    await waitFor(() => { expect(cleanupMock.setDiskGuard).toHaveBeenCalledWith("w1", { enabled: true, min_free_gb: 10, resume_free_gb: 20 }); });
  });

  it("shows an engaged guard and deletes it", async () => {
    await renderCard(configWithRule);
    expect(screen.getByText("settings.cleanup.guard.engaged")).toBeInTheDocument();

    const editButtons = screen.getAllByRole("button", { name: "common.edit" });
    fireEvent.click(editButtons[editButtons.length - 1]);
    expect(screen.getByLabelText("settings.cleanup.guard.minFree")).toHaveValue(5);
    fireEvent.click(screen.getByRole("button", { name: "settings.cleanup.guard.delete" }));
    await waitFor(() => { expect(cleanupMock.deleteDiskGuard).toHaveBeenCalledWith("w1"); });
  });

  it("reports a configuration that cannot be loaded", async () => {
    vi.mocked(cleanupMock.getConfig).mockResolvedValue({ error: "boom" });
    render(<CleanupCard />);

    await waitFor(async () => { expect((await toastMock()).error).toHaveBeenCalledWith("settings.cleanup.loadError"); });
  });

  describe("simulation", () => {
    const plan: CleanupPlan = {
      dry_run: true,
      generated_at: "2026-12-24T12:00:00Z",
      counts: { would_apply: 1, skipped: 1 },
      workers: [{
        worker_id: "w1",
        worker_name: "Seedbox",
        issues: [],
        torrents: [
          { hash: "a", name: "Ubuntu ISO", rule: "default", action: "remove", reason: "ratio 2.50 reached the goal of 2.00", status: "would_apply" },
          { hash: "b", name: "Private thing", rule: "default", action: "remove", reason: "ratio 3.00 reached the goal of 2.00", status: "skipped", detail: "private torrent" },
        ],
        disk: { decision: "pause_downloads", free_gb: 3.2, min_free_gb: 5, resume_free_gb: 10, engaged: false, status: "would_apply", torrents: ["Big download"] },
      }],
    };

    it("shows what the next round would do", async () => {
      vi.mocked(cleanupMock.simulate).mockResolvedValue({ data: plan });
      await renderCard();
      fireEvent.click(screen.getByRole("button", { name: "settings.cleanup.simulation.run" }));

      expect(await screen.findByText("Ubuntu ISO")).toBeInTheDocument();
      expect(screen.getByText("private torrent")).toBeInTheDocument();
      expect(screen.getByText("settings.cleanup.simulation.status.would_apply")).toBeInTheDocument();
      expect(screen.getByText("settings.cleanup.simulation.status.skipped")).toBeInTheDocument();
      expect(screen.getByText("settings.cleanup.simulation.disk.pause_downloads")).toBeInTheDocument();
    });

    it("lists the tags and actions of the dead torrent detector", async () => {
      const issues: CleanupPlan["workers"][number]["issues"] = [
        { hash: "c", name: "Stuck ISO", reason: "stalled", kind: "tag", status: "would_apply" },
        { hash: "d", name: "Gone ISO", reason: "unregistered", kind: "action", action: "remove", status: "skipped", detail: "private torrent" },
      ];
      vi.mocked(cleanupMock.simulate).mockResolvedValue({ data: { ...plan, workers: [{ ...plan.workers[0], torrents: [], disk: undefined, issues }] } });
      await renderCard();
      fireEvent.click(screen.getByRole("button", { name: "settings.cleanup.simulation.run" }));

      expect(await screen.findByText("Stuck ISO")).toBeInTheDocument();
      expect(screen.getByText("settings.cleanup.issues.steps.tag")).toBeInTheDocument();
      expect(screen.getByText("Gone ISO")).toBeInTheDocument();
      expect(screen.getByText("settings.cleanup.issues.actions.remove")).toBeInTheDocument();
    });

    it("says when there is nothing to do", async () => {
      vi.mocked(cleanupMock.simulate).mockResolvedValue({ data: { ...plan, workers: [{ worker_id: "w1", worker_name: "Seedbox", torrents: [], issues: [] }] } });
      await renderCard();
      fireEvent.click(screen.getByRole("button", { name: "settings.cleanup.simulation.run" }));

      expect(await screen.findByText("settings.cleanup.simulation.nothing")).toBeInTheDocument();
    });

    it("reports a failed simulation", async () => {
      vi.mocked(cleanupMock.simulate).mockResolvedValue({ error: "boom" });
      await renderCard();
      fireEvent.click(screen.getByRole("button", { name: "settings.cleanup.simulation.run" }));

      await waitFor(async () => { expect((await toastMock()).error).toHaveBeenCalledWith("boom"); });
    });
  });
});
