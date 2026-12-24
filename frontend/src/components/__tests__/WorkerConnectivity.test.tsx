import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { WorkerConnectivity } from "@/components/WorkerConnectivity";
import type { GluetunConfig, WorkerConnectivity as Connectivity } from "@/types/worker";

const serviceMock = vi.hoisted(() => ({
  getConnectivity: vi.fn(),
  getGluetunConfig: vi.fn(),
  saveGluetunConfig: vi.fn(),
  deleteGluetunConfig: vi.fn(),
  syncGluetunPort: vi.fn(),
}));
const toastMock = vi.hoisted(() => ({ success: vi.fn(), error: vi.fn() }));

vi.mock("@/services/workers", () => ({ workerService: serviceMock }));
vi.mock("sonner", () => ({ toast: toastMock }));

// A stable t: the component memoizes loaders on it.
function translate(_key: string, fallback?: string | Record<string, unknown>, values?: Record<string, unknown>) {
  const text = typeof fallback === "string" ? fallback : _key;
  return Object.entries(values ?? {}).reduce((acc, [name, value]) => acc.replace(`{{${name}}}`, String(value)), text);
}
const i18n = { language: "en-US" };
vi.mock("react-i18next", () => ({ useTranslation: () => ({ t: translate, i18n }) }));

const unconfigured: GluetunConfig = {
  configured: false, enabled: false, url: "", username: "", has_api_key: false, has_password: false,
  last_checked_at: null, last_synced_at: null, last_port: null, last_error: "",
};

const connectivity = (overrides: Partial<Connectivity> = {}): Connectivity => ({
  gluetun_configured: true,
  gluetun_enabled: true,
  vpn_public_ip: "203.0.113.7",
  forwarded_port: 4321,
  qbittorrent_port: 6881,
  connection_status: "firewalled",
  in_sync: false,
  last_checked_at: null,
  last_synced_at: null,
  ...overrides,
});

beforeEach(() => {
  vi.clearAllMocks();
  serviceMock.getGluetunConfig.mockResolvedValue({ data: unconfigured });
});

describe("WorkerConnectivity status", () => {
  it("shows both ports, the VPN address and the connection status", async () => {
    serviceMock.getConnectivity.mockResolvedValue({ data: connectivity() });

    render(<WorkerConnectivity workerId="w1" isAdmin={false} />);

    expect(await screen.findByText("203.0.113.7")).toBeInTheDocument();
    expect(screen.getByText("4321")).toBeInTheDocument();
    expect(screen.getByText("6881")).toBeInTheDocument();
    expect(screen.getByText("Firewalled")).toBeInTheDocument();
    expect(screen.getByText("Ports differ")).toBeInTheDocument();
    expect(serviceMock.getConnectivity).toHaveBeenCalledWith("w1");
  });

  it("only offers the settings and the manual sync to administrators", async () => {
    serviceMock.getConnectivity.mockResolvedValue({ data: connectivity() });

    render(<WorkerConnectivity workerId="w1" isAdmin={false} />);

    await screen.findByText("203.0.113.7");
    expect(screen.queryByText("Sync port now")).not.toBeInTheDocument();
    expect(screen.queryByText("Gluetun port forwarding")).not.toBeInTheDocument();
    expect(serviceMock.getGluetunConfig).not.toHaveBeenCalled();
  });

  it("hides the Gluetun fields for a worker without Gluetun", async () => {
    serviceMock.getConnectivity.mockResolvedValue({
      data: connectivity({ gluetun_configured: false, vpn_public_ip: null, forwarded_port: null, in_sync: null }),
    });

    render(<WorkerConnectivity workerId="w1" isAdmin={false} />);

    expect(await screen.findByText("6881")).toBeInTheDocument();
    expect(screen.queryByText("VPN public IP")).not.toBeInTheDocument();
    expect(screen.queryByText("Ports differ")).not.toBeInTheDocument();
    expect(screen.queryByText("Ports match")).not.toBeInTheDocument();
  });

  it("warns about each side it could not read, and about a failed sync", async () => {
    serviceMock.getConnectivity.mockResolvedValue({
      data: connectivity({
        forwarded_port: null, in_sync: null, qbittorrent_port: null, connection_status: "",
        gluetun_error: "gluetun has no forwarded port yet",
        qbittorrent_error: "worker offline",
        last_error: "gluetun has no forwarded port yet",
      }),
    });

    render(<WorkerConnectivity workerId="w1" isAdmin={false} />);

    expect(await screen.findByText("Could not read Gluetun: gluetun has no forwarded port yet")).toBeInTheDocument();
    expect(screen.getByText("Could not read qBittorrent: worker offline")).toBeInTheDocument();
    expect(screen.getByText("The last sync failed and left the port unchanged: gluetun has no forwarded port yet")).toBeInTheDocument();
    expect(screen.getByText("Unknown")).toBeInTheDocument();
  });

  it("reports a load failure", async () => {
    serviceMock.getConnectivity.mockResolvedValue({ error: "boom" });

    render(<WorkerConnectivity workerId="w1" isAdmin={false} />);

    await waitFor(() => { expect(toastMock.error).toHaveBeenCalledWith("boom"); });
  });
});

describe("WorkerConnectivity manual sync", () => {
  it("syncs now and reloads the status", async () => {
    serviceMock.getConnectivity.mockResolvedValue({ data: connectivity() });
    serviceMock.syncGluetunPort.mockResolvedValue({ data: { forwarded_port: 4321, previous_port: 6881, changed: true, checked_at: "" } });

    render(<WorkerConnectivity workerId="w1" isAdmin />);
    fireEvent.click(await screen.findByText("Sync port now"));

    await waitFor(() => { expect(toastMock.success).toHaveBeenCalledWith("Listen port changed to 4321"); });
    expect(serviceMock.syncGluetunPort).toHaveBeenCalledWith("w1");
    expect(serviceMock.getConnectivity).toHaveBeenCalledTimes(2);
  });

  it("says so when the port was already right", async () => {
    serviceMock.getConnectivity.mockResolvedValue({ data: connectivity() });
    serviceMock.syncGluetunPort.mockResolvedValue({ data: { forwarded_port: 4321, previous_port: 4321, changed: false, checked_at: "" } });

    render(<WorkerConnectivity workerId="w1" isAdmin />);
    fireEvent.click(await screen.findByText("Sync port now"));

    await waitFor(() => { expect(toastMock.success).toHaveBeenCalledWith("Listen port already 4321"); });
  });

  it("shows the failure and still reloads", async () => {
    serviceMock.getConnectivity.mockResolvedValue({ data: connectivity() });
    serviceMock.syncGluetunPort.mockResolvedValue({ error: "Could not sync the forwarded port" });

    render(<WorkerConnectivity workerId="w1" isAdmin />);
    fireEvent.click(await screen.findByText("Sync port now"));

    await waitFor(() => { expect(toastMock.error).toHaveBeenCalledWith("Could not sync the forwarded port"); });
    expect(serviceMock.getConnectivity).toHaveBeenCalledTimes(2);
  });

  it("is not offered before Gluetun is configured", async () => {
    serviceMock.getConnectivity.mockResolvedValue({ data: connectivity({ gluetun_configured: false, forwarded_port: null, in_sync: null }) });

    render(<WorkerConnectivity workerId="w1" isAdmin />);

    await screen.findByText("6881");
    expect(screen.queryByText("Sync port now")).not.toBeInTheDocument();
  });
});

describe("Gluetun settings", () => {
  beforeEach(() => {
    serviceMock.getConnectivity.mockResolvedValue({ data: connectivity({ gluetun_configured: false, forwarded_port: null, in_sync: null }) });
  });

  it("requires a URL before saving", async () => {
    render(<WorkerConnectivity workerId="w1" isAdmin />);
    fireEvent.click(await screen.findByText("Save"));

    expect(toastMock.error).toHaveBeenCalledWith("Enter the control server URL");
    expect(serviceMock.saveGluetunConfig).not.toHaveBeenCalled();
  });

  it("saves the URL with automatic sync off unless asked for, and clears credentials", async () => {
    serviceMock.saveGluetunConfig.mockResolvedValue({ data: { ...unconfigured, configured: true, url: "http://gluetun:8000" } });

    render(<WorkerConnectivity workerId="w1" isAdmin />);
    fireEvent.change(await screen.findByLabelText("Control server URL"), { target: { value: " http://gluetun:8000 " } });
    fireEvent.click(screen.getByText("Save"));

    await waitFor(() => { expect(serviceMock.saveGluetunConfig).toHaveBeenCalled(); });
    expect(serviceMock.saveGluetunConfig).toHaveBeenCalledWith("w1", {
      enabled: false, url: "http://gluetun:8000", api_key: "", username: "", password: "",
    });
    expect(toastMock.success).toHaveBeenCalledWith("Gluetun settings saved");
  });

  it("keeps a stored credential that is left blank", async () => {
    serviceMock.getGluetunConfig.mockResolvedValue({
      data: { ...unconfigured, configured: true, enabled: true, url: "http://gluetun:8000", has_api_key: true },
    });
    serviceMock.saveGluetunConfig.mockResolvedValue({ data: { ...unconfigured, configured: true, enabled: true, url: "http://gluetun:8000", has_api_key: true } });

    render(<WorkerConnectivity workerId="w1" isAdmin />);
    const key = await screen.findByLabelText("API key");
    expect(key).toHaveValue("");
    expect(key).toHaveAttribute("placeholder", "Unchanged, type to replace");
    fireEvent.click(screen.getByText("Save"));

    await waitFor(() => { expect(serviceMock.saveGluetunConfig).toHaveBeenCalled(); });
    const sent = serviceMock.saveGluetunConfig.mock.calls[0][1] as Record<string, unknown>;
    expect(sent.enabled).toBe(true);
    expect(sent.api_key).toBeUndefined();
  });

  it("sends a replaced basic-auth password and drops the API key", async () => {
    serviceMock.getGluetunConfig.mockResolvedValue({
      data: { ...unconfigured, configured: true, url: "http://gluetun:8000", username: "ops", has_password: true },
    });
    serviceMock.saveGluetunConfig.mockResolvedValue({ data: unconfigured });

    render(<WorkerConnectivity workerId="w1" isAdmin />);
    fireEvent.change(await screen.findByLabelText("Password"), { target: { value: "new-pw" } });
    fireEvent.click(screen.getByText("Save"));

    await waitFor(() => { expect(serviceMock.saveGluetunConfig).toHaveBeenCalled(); });
    expect(serviceMock.saveGluetunConfig).toHaveBeenCalledWith("w1", {
      enabled: false, url: "http://gluetun:8000", api_key: "", username: "ops", password: "new-pw",
    });
  });

  it("shows a save failure and keeps the form", async () => {
    serviceMock.saveGluetunConfig.mockResolvedValue({ error: "url must be an http or https address" });

    render(<WorkerConnectivity workerId="w1" isAdmin />);
    fireEvent.change(await screen.findByLabelText("Control server URL"), { target: { value: "gluetun" } });
    fireEvent.click(screen.getByText("Save"));

    await waitFor(() => { expect(toastMock.error).toHaveBeenCalledWith("url must be an http or https address"); });
    expect(screen.getByLabelText("Control server URL")).toHaveValue("gluetun");
  });

  it("removes the settings", async () => {
    serviceMock.getGluetunConfig.mockResolvedValue({ data: { ...unconfigured, configured: true, url: "http://gluetun:8000" } });
    serviceMock.deleteGluetunConfig.mockResolvedValue({ data: null });

    render(<WorkerConnectivity workerId="w1" isAdmin />);
    fireEvent.click(await screen.findByText("Remove"));

    await waitFor(() => { expect(serviceMock.deleteGluetunConfig).toHaveBeenCalledWith("w1"); });
    await waitFor(() => { expect(screen.getByLabelText("Control server URL")).toHaveValue(""); });
    expect(screen.queryByText("Remove")).not.toBeInTheDocument();
    expect(toastMock.success).toHaveBeenCalledWith("Gluetun settings removed");
  });

  it("does not offer Remove before anything is configured", async () => {
    render(<WorkerConnectivity workerId="w1" isAdmin />);
    await screen.findByText("Save");
    expect(screen.queryByText("Remove")).not.toBeInTheDocument();
  });
});
