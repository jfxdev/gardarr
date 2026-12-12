import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { PushNotifications } from "../PushNotifications";

const mock = vi.hoisted(() => ({
  config: vi.fn(),
  register: vi.fn(),
  update: vi.fn(),
  remove: vi.fn(),
  getRegistration: vi.fn(),
  getSubscription: vi.fn(),
  subscribe: vi.fn(),
  unsubscribe: vi.fn(),
  t: (key: string) => key,
}));

vi.mock("react-i18next", () => ({
  useTranslation: () => ({ t: mock.t, i18n: { language: "pt-BR" } }),
}));

vi.mock("@/lib/api", () => ({
  api: { get: mock.config, put: mock.register, patch: mock.update, delete: mock.remove },
}));

const current = {
  id: "c5b83ef8-f066-4361-be38-e14d095a4b67",
  label: "Laptop",
  current: true,
  events: ["completed", "error"],
  show_names: false,
  last_seen_at: "2026-12-12T12:00:00Z",
};

const subscription = {
  toJSON: () => ({
    endpoint: "https://fcm.googleapis.com/fcm/send/test",
    keys: { p256dh: "browser-public-key", auth: "browser-auth-key" },
  }),
  unsubscribe: mock.unsubscribe,
};

describe("push preferences", () => {
  const originalServiceWorker = Object.getOwnPropertyDescriptor(navigator, "serviceWorker");

  beforeEach(() => {
    vi.resetAllMocks();
    sessionStorage.clear();
    vi.stubGlobal("isSecureContext", true);
    vi.stubGlobal("matchMedia", () => ({ matches: false }));
    vi.stubGlobal("PushManager", class {});
    vi.stubGlobal("Notification", { permission: "default" });
    Object.defineProperty(navigator, "serviceWorker", {
      configurable: true,
      value: {
        controller: { scriptURL: "https://gardarr.example.test/sw.js?v=5" },
        getRegistration: mock.getRegistration,
        addEventListener: vi.fn(),
        removeEventListener: vi.fn(),
      },
    });
    mock.config.mockResolvedValue({ data: { public_key: "AQID", devices: [] } });
    mock.getRegistration.mockResolvedValue({
      pushManager: { getSubscription: mock.getSubscription, subscribe: mock.subscribe },
    });
    mock.getSubscription.mockResolvedValue(null);
    mock.subscribe.mockResolvedValue(subscription);
    mock.register.mockResolvedValue({ status: 204 });
    mock.remove.mockResolvedValue({ status: 204 });
    mock.update.mockResolvedValue({ status: 204 });
    mock.unsubscribe.mockResolvedValue(true);
  });

  afterEach(() => {
    vi.unstubAllGlobals();
    if (originalServiceWorker) Object.defineProperty(navigator, "serviceWorker", originalServiceWorker);
    else Reflect.deleteProperty(navigator, "serviceWorker");
  });

  it("asks for permission only after clicking and registers the browser with VAPID", async () => {
    render(<PushNotifications />);

    const activate = await screen.findByRole("button", { name: "profile.push.activate" });
    await waitFor(() => { expect(activate).toBeEnabled(); });
    expect(mock.subscribe).not.toHaveBeenCalled();
    fireEvent.click(activate);

    await waitFor(() => {
      expect(mock.subscribe).toHaveBeenCalledOnce();
      expect(mock.subscribe).toHaveBeenCalledWith({
        userVisibleOnly: true,
        applicationServerKey: new Uint8Array([1, 2, 3]),
      });
      expect(mock.register).toHaveBeenCalledWith("/profile/push/devices/current", {
        subscription: subscription.toJSON(), locale: "pt-BR", label: "profile.push.defaultLabel",
      });
    });
  });

  it("explains insecure origins and still allows management of existing devices", async () => {
    vi.stubGlobal("isSecureContext", false);
    mock.config.mockResolvedValue({ data: { public_key: "AQID", devices: [{ ...current, current: false }] } });
    render(<PushNotifications />);

    expect(screen.getByRole("status")).toHaveTextContent("profile.push.capability.insecure");
    expect(screen.queryByRole("button", { name: "profile.push.activate" })).not.toBeInTheDocument();
    fireEvent.click(await screen.findByRole("button", { name: "profile.push.revoke" }));
    await waitFor(() => { expect(mock.remove).toHaveBeenCalledWith(`/profile/push/devices/${current.id}`); });
    expect(mock.unsubscribe).not.toHaveBeenCalled();
  });

  it("sends only changed preferences and cleans up the local subscription after revoking", async () => {
    mock.config.mockResolvedValue({ data: { public_key: "AQID", devices: [current] } });
    mock.getSubscription.mockResolvedValue(subscription);
    render(<PushNotifications />);

    const form = await screen.findByRole("form", { name: "Laptop" });
    const save = within(form).getByRole("button", { name: "profile.push.save" });
    await waitFor(() => { expect(save).toBeEnabled(); });
    fireEvent.click(within(form).getByRole("checkbox", { name: "profile.push.showNames" }));
    fireEvent.click(save);
    await waitFor(() => {
      expect(mock.update).toHaveBeenCalledWith(`/profile/push/devices/${current.id}`, { show_names: true });
      expect(save).toBeEnabled();
    });

    fireEvent.click(within(form).getByRole("button", { name: "profile.push.revoke" }));
    await waitFor(() => { expect(mock.unsubscribe).toHaveBeenCalledOnce(); });
  });

  it("shows blocked permission without trying to subscribe", async () => {
    vi.stubGlobal("Notification", { permission: "denied" });
    render(<PushNotifications />);
    expect(screen.getByRole("status")).toHaveTextContent("profile.push.capability.denied");
    expect(screen.queryByRole("button", { name: "profile.push.activate" })).not.toBeInTheDocument();
    expect(mock.subscribe).not.toHaveBeenCalled();
    await screen.findByText("profile.push.empty");
  });

  it("loads preferences once the push-capable service worker controls the page", async () => {
    Object.defineProperty(navigator.serviceWorker, "controller", { configurable: true, value: null });
    render(<PushNotifications />);

    expect(screen.getByRole("status")).toHaveTextContent("profile.push.capability.pending");
    expect(mock.config).not.toHaveBeenCalled();
    Object.defineProperty(navigator.serviceWorker, "controller", {
      configurable: true,
      value: { scriptURL: "https://gardarr.example.test/sw.js?v=5" },
    });
    fireEvent.focus(window);

    const activate = await screen.findByRole("button", { name: "profile.push.activate" });
    await waitFor(() => { expect(activate).toBeEnabled(); });
  });

  it("recovers from an unavailable device list without subscribing automatically", async () => {
    mock.config.mockResolvedValueOnce({ error: "Network unavailable" });
    render(<PushNotifications />);

    await screen.findByRole("alert");
    fireEvent.click(screen.getByRole("button", { name: "profile.push.retry" }));
    await screen.findByText("profile.push.empty");
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
    expect(mock.subscribe).not.toHaveBeenCalled();
  });

  it("replaces an orphaned browser subscription only on explicit activation", async () => {
    mock.getSubscription.mockResolvedValue(subscription);
    mock.register.mockResolvedValueOnce({ error: "Could not save device" });
    render(<PushNotifications />);

    const activate = await screen.findByRole("button", { name: "profile.push.activate" });
    await waitFor(() => { expect(activate).toBeEnabled(); });
    expect(mock.unsubscribe).not.toHaveBeenCalled();
    fireEvent.click(activate);

    await screen.findByRole("alert");
    expect(mock.unsubscribe).toHaveBeenCalledBefore(mock.subscribe);
    expect(mock.register).toHaveBeenCalledOnce();
    expect(activate).toBeEnabled();
  });

  it("keeps showing a device when revocation fails", async () => {
    mock.config.mockResolvedValue({ data: { public_key: "AQID", devices: [current] } });
    mock.getSubscription.mockResolvedValue(subscription);
    mock.remove.mockResolvedValueOnce({ error: "Could not revoke device" });
    render(<PushNotifications />);

    const revoke = await screen.findByRole("button", { name: "profile.push.revoke" });
    await waitFor(() => { expect(revoke).toBeEnabled(); });
    fireEvent.click(revoke);
    await screen.findByRole("alert");

    expect(screen.getByRole("form", { name: "Laptop" })).toBeInTheDocument();
    expect(mock.unsubscribe).not.toHaveBeenCalled();
  });

  it("manages existing devices when the browser has no service worker API", async () => {
    Reflect.deleteProperty(navigator, "serviceWorker");
    render(<PushNotifications />);

    expect(screen.getByRole("status")).toHaveTextContent("profile.push.capability.unsupported");
    await screen.findByText("profile.push.empty");
    expect(mock.getRegistration).not.toHaveBeenCalled();
  });

  it("stops probing the browser after a pending registration lookup is cancelled", async () => {
    let completeLookup: (() => void) | undefined;
    mock.getRegistration.mockReturnValueOnce(new Promise((resolve) => {
      completeLookup = () => {
        resolve({ pushManager: { getSubscription: mock.getSubscription } });
      };
    }));
    const view = render(<PushNotifications />);
    await waitFor(() => { expect(mock.getRegistration).toHaveBeenCalledOnce(); });

    view.unmount();
    await act(async () => {
      completeLookup?.();
      await Promise.resolve();
    });

    expect(mock.getSubscription).not.toHaveBeenCalled();
  });

  it("retries a new subscription after reconnect fails, including after reloading the profile", async () => {
    mock.config.mockResolvedValue({ data: { public_key: "AQID", devices: [current] } });
    mock.register.mockResolvedValueOnce({ error: "Network unavailable" });
    const view = render(<PushNotifications />);
    const reconnect = await screen.findByRole("button", { name: "profile.push.reconnect" });
    await waitFor(() => { expect(reconnect).toBeEnabled(); });
    fireEvent.click(reconnect);
    await screen.findByRole("alert");
    view.unmount();

    mock.getSubscription.mockResolvedValue(subscription);
    render(<PushNotifications />);
    const retry = await screen.findByRole("button", { name: "profile.push.reconnect" });
    await waitFor(() => { expect(retry).toBeEnabled(); });
    await waitFor(() => { expect(mock.getSubscription).toHaveBeenCalledTimes(2); });
    fireEvent.click(retry);
    await waitFor(() => { expect(mock.register).toHaveBeenCalledTimes(2); });
    expect(mock.subscribe).toHaveBeenCalledOnce();
    expect(mock.remove).not.toHaveBeenCalled();
    expect(screen.getByRole("form", { name: "Laptop" })).toBeInTheDocument();
  });

});
