import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import Trackers from "@/Trackers";
import type { TrackerHealthReport, TrackerSettings } from "@/types/tracker";

const serviceMock = vi.hoisted(() => ({
  getHealth: vi.fn(),
  reinforce: vi.fn(),
  resolve: vi.fn(),
  getSettings: vi.fn(),
  updateSettings: vi.fn(),
}));
vi.mock("@/services/trackers", () => ({ trackerService: serviceMock }));

const authMock = vi.hoisted(() => ({ role: "admin" }));
vi.mock("@/contexts/auth-hooks", () => ({ useAuth: () => ({ user: { role: authMock.role } }) }));

vi.mock("sonner", () => ({ toast: { success: vi.fn(), error: vi.fn(), warning: vi.fn() } }));

// A stable reference: the page's data-loading callbacks depend on t
function translate(key: string, opts?: Record<string, unknown>) {
  if (typeof opts?.count === "number") return `${key}(${opts.count})`;
  return key;
}
const i18n = { language: "en-US" };
vi.mock("react-i18next", () => ({ useTranslation: () => ({ t: translate, i18n }) }));

vi.mock("@/components/ui/dialog", () => ({
  Dialog: ({ children, open }: { children: React.ReactNode; open: boolean }) => (open ? <div>{children}</div> : null),
  DialogContent: ({ children }: { children: React.ReactNode }) => <div>{children}</div>,
  DialogHeader: ({ children }: { children: React.ReactNode }) => <div>{children}</div>,
  DialogTitle: ({ children }: { children: React.ReactNode }) => <div>{children}</div>,
  DialogDescription: ({ children }: { children: React.ReactNode }) => <div>{children}</div>,
  DialogFooter: ({ children }: { children: React.ReactNode }) => <div>{children}</div>,
}));

const report: TrackerHealthReport = {
  generated_at: "2026-12-24T12:00:00Z",
  torrents: 12,
  dead_after_days: 7,
  partial: false,
  hosts: [
    {
      host: "udp://dead.example:6969", torrents: 5, working: 0, not_working: 5, updating: 0, not_contacted: 0,
      private_torrents: 1, workers: 2, top_message: "timed out", top_message_count: 4,
      failing: true, failing_since: "2026-12-01T00:00:00Z", dead: true,
    },
    {
      host: "udp://live.example:6969", torrents: 9, working: 9, not_working: 0, updating: 0, not_contacted: 0,
      private_torrents: 0, workers: 1, failing: false, dead: false,
    },
  ],
};

const settings: TrackerSettings = {
  list_url: "https://example.org/list.txt",
  default_list_url: "https://example.org/default.txt",
  auto_reinforce: false,
  auto_stalled_hours: 6,
  dead_after_days: 7,
  updated_at: "2026-12-24T12:00:00Z",
};

const preview = { dry_run: true, matched: 1, counts: { would_apply: 1 }, results: [] };

describe("Trackers page", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    authMock.role = "admin";
    serviceMock.getHealth.mockResolvedValue({ data: report });
    serviceMock.getSettings.mockResolvedValue({ data: settings });
    serviceMock.updateSettings.mockResolvedValue({ data: { ...settings, auto_reinforce: true } });
    serviceMock.reinforce.mockResolvedValue({ data: preview });
    serviceMock.resolve.mockResolvedValue({ data: preview });
  });

  it("lists each host with its status and offers fixes only for failing ones", async () => {
    render(<Trackers />);

    const dead = (await screen.findByText("udp://dead.example:6969")).closest("tr");
    const live = screen.getByText("udp://live.example:6969").closest("tr");
    if (!dead || !live) throw new Error("rows missing");

    expect(within(dead).getByText("trackers.health.dead")).toBeInTheDocument();
    expect(within(dead).getByText("timed out")).toBeInTheDocument();
    expect(within(dead).getByRole("button", { name: "trackers.health.remove" })).toBeInTheDocument();
    expect(within(live).getByText("trackers.health.working", { selector: "div,span" })).toBeInTheDocument();
    expect(within(live).queryByRole("button")).not.toBeInTheDocument();
    expect(serviceMock.getHealth).toHaveBeenCalledWith(false);
  });

  it("scans again on request", async () => {
    render(<Trackers />);
    await screen.findByText("udp://dead.example:6969");

    fireEvent.click(screen.getByRole("button", { name: /trackers.health.refresh/ }));

    await waitFor(() => { expect(serviceMock.getHealth).toHaveBeenLastCalledWith(true); });
  });

  it("previews removing a dead host and only changes it on confirmation", async () => {
    render(<Trackers />);
    fireEvent.click(await screen.findByRole("button", { name: "trackers.health.remove" }));

    await waitFor(() => {
      expect(serviceMock.resolve).toHaveBeenCalledWith({ host: "udp://dead.example:6969", action: "remove", dry_run: true });
    });
    expect(serviceMock.resolve).toHaveBeenCalledTimes(1);

    // The dialog's apply button has the same label as the row's, and comes last
    await waitFor(() => { expect(screen.getAllByRole("button", { name: "trackers.health.remove" })).toHaveLength(2); });
    const apply = screen.getAllByRole("button", { name: "trackers.health.remove" }).at(-1);
    if (!apply) throw new Error("apply button missing");
    fireEvent.click(apply);

    await waitFor(() => {
      expect(serviceMock.resolve).toHaveBeenLastCalledWith({ host: "udp://dead.example:6969", action: "remove", dry_run: false });
    });
  });

  it("replaces a dead host with the URL the user types", async () => {
    render(<Trackers />);
    fireEvent.click(await screen.findByRole("button", { name: "trackers.health.replace" }));
    const url = "udp://new.example:6969/announce";
    fireEvent.change(screen.getByLabelText("trackers.resolve.replaceWith"), { target: { value: url } });
    fireEvent.click(screen.getByRole("button", { name: "trackers.resolve.continue" }));

    await waitFor(() => {
      expect(serviceMock.resolve).toHaveBeenCalledWith({
        host: "udp://dead.example:6969", action: "replace", replace_with: url, dry_run: true,
      });
    });
  });

  it("previews reinforcing stalled torrents with the typed hours", async () => {
    render(<Trackers />);
    await screen.findByText("udp://dead.example:6969");

    fireEvent.change(screen.getByLabelText("trackers.reinforce.stalledHours"), { target: { value: "12" } });
    fireEvent.click(screen.getByRole("button", { name: "trackers.reinforce.preview" }));

    await waitFor(() => {
      expect(serviceMock.reinforce).toHaveBeenCalledWith({ stalled_hours: 12, dry_run: true });
    });
  });

  it("saves settings for an administrator", async () => {
    render(<Trackers />);
    const input = await screen.findByLabelText("trackers.settings.listUrl");
    fireEvent.change(input, { target: { value: "https://example.org/other.txt" } });
    fireEvent.click(screen.getByRole("button", { name: "trackers.settings.save" }));

    await waitFor(() => {
      expect(serviceMock.updateSettings).toHaveBeenCalledWith({
        list_url: "https://example.org/other.txt", auto_stalled_hours: 6, dead_after_days: 7,
      });
    });
  });

  it("refuses non-numeric hours without calling the API", async () => {
    render(<Trackers />);
    fireEvent.change(await screen.findByLabelText("trackers.settings.autoHours"), { target: { value: "" } });
    fireEvent.click(screen.getByRole("button", { name: "trackers.settings.save" }));

    expect(await screen.findByText("trackers.settings.invalidNumbers")).toBeInTheDocument();
    expect(serviceMock.updateSettings).not.toHaveBeenCalled();
  });

  it("hides the settings from other users", async () => {
    authMock.role = "user";
    render(<Trackers />);
    await screen.findByText("udp://dead.example:6969");

    expect(screen.queryByLabelText("trackers.settings.listUrl")).not.toBeInTheDocument();
    expect(serviceMock.getSettings).not.toHaveBeenCalled();
  });

  it("shows a load failure", async () => {
    serviceMock.getHealth.mockResolvedValue({ error: "boom" });
    render(<Trackers />);

    expect(await screen.findByText("boom")).toBeInTheDocument();
  });
});
