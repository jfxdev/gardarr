import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes, useLocation } from "react-router";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import LoginPage from "@/Login";
import ProtectedRoute from "@/components/ProtectedRoute";
import { AuthProvider } from "@/contexts/AuthContext";
import { useAuth } from "@/contexts/auth-hooks";

const mock = vi.hoisted(() => ({
  toastError: vi.fn(),
  getRegistration: vi.fn(),
  unsubscribe: vi.fn(),
  fetch: vi.fn(),
  translate: (key: string) => key,
}));

vi.mock("sonner", () => ({ toast: { error: mock.toastError } }));
vi.mock("react-i18next", () => ({ useTranslation: () => ({ t: mock.translate }) }));

const account = {
  email: "firefox@example.test",
  uuid: "4f1990f3-197d-48c4-92b9-5b29016fe325",
  created_at: "2026-12-12T12:00:00Z",
};

function TorrentsDestination() {
  const { search } = useLocation();
  const { logout, user } = useAuth();
  return (
    <>
      <output>{search}</output>
      <p>{user?.email}</p>
      <button type="button" onClick={() => { void logout(); }}>Sign out</button>
      <button type="button" onClick={() => { void logout(true); }}>Sign out everywhere</button>
    </>
  );
}

function renderAuth(path: string) {
  return render(
    <MemoryRouter initialEntries={[path]}>
      <AuthProvider>
        <Routes>
          <Route path="/" element={<p>Dashboard</p>} />
          <Route path="/login" element={<LoginPage />} />
          <Route path="/torrents" element={<ProtectedRoute><TorrentsDestination /></ProtectedRoute>} />
        </Routes>
      </AuthProvider>
    </MemoryRouter>,
  );
}

describe("authentication for Web Push", () => {
  const originalServiceWorker = Object.getOwnPropertyDescriptor(navigator, "serviceWorker");
  const eventID = "ea28552e-7dd0-4eea-83a9-bf6b5056a9f2";
  let authenticated: boolean;
  let logoutStatus: number;

  beforeEach(() => {
    authenticated = false;
    logoutStatus = 204;
    vi.resetAllMocks();
    vi.stubGlobal("fetch", mock.fetch);
    vi.stubGlobal("PushManager", class {});
    mock.getRegistration.mockResolvedValue({
      pushManager: { getSubscription: () => Promise.resolve({ unsubscribe: mock.unsubscribe }) },
    });
    mock.unsubscribe.mockResolvedValue(true);
    Object.defineProperty(navigator, "serviceWorker", {
      configurable: true,
      value: { getRegistration: mock.getRegistration },
    });

    mock.fetch.mockImplementation(async (url: string) => {
      switch (url) {
        case "/v1/auth/me":
          return authenticated ? Response.json({ user: account }) : Response.json({ error: "Expired" }, { status: 401 });
        case "/v1/auth/login":
          authenticated = true;
          return Response.json({ user: account });
        case "/v1/auth/logout":
        case "/v1/auth/logout-all":
          return logoutStatus === 204 ? new Response(null, { status: 204 })
            : Response.json({ error: "Logout failed" }, { status: logoutStatus });
        case "/v1/profile/preferences":
          return Response.json({ theme: "dark" });
        default:
          return Response.json({ initialized: true });
      }
    });
  });

  afterEach(() => {
    vi.unstubAllGlobals();
    if (originalServiceWorker) Object.defineProperty(navigator, "serviceWorker", originalServiceWorker);
    else Reflect.deleteProperty(navigator, "serviceWorker");
  });

  it("preserves a notification link through sign-in", async () => {
    const user = userEvent.setup();
    renderAuth(`/torrents?event=${eventID}`);

    await user.type(await screen.findByLabelText("auth.login.email"), account.email);
    await user.type(screen.getByLabelText("auth.login.password"), "test-only-password");
    await user.click(screen.getByRole("button", { name: "auth.login.submit" }));

    expect(await screen.findByText(`?event=${eventID}`)).toBeInTheDocument();
    expect(screen.getByText(account.email)).toBeInTheDocument();
    expect(mock.fetch).toHaveBeenCalledWith("/v1/auth/me", expect.objectContaining({ cache: "no-store" }));
  });

  it("redirects an already signed-in user from login to the notification target", async () => {
    authenticated = true;
    renderAuth(`/login?event=${eventID}`);

    expect(await screen.findByText(`?event=${eventID}`)).toBeInTheDocument();
  });

  it.each([
    ["Sign out", "/v1/auth/logout", 204],
    ["Sign out everywhere", "/v1/auth/logout-all", 204],
    ["Sign out", "/v1/auth/logout", 401],
  ])("cleans up this browser after %s returns %s with status %s", async (label, endpoint, status) => {
    authenticated = true;
    logoutStatus = status;
    renderAuth("/torrents");

    fireEvent.click(await screen.findByRole("button", { name: label }));
    await screen.findByLabelText("auth.login.email");
    expect(mock.fetch).toHaveBeenCalledWith(endpoint, expect.objectContaining({ method: "POST" }));
    expect(mock.unsubscribe).toHaveBeenCalledOnce();
  });

  it("keeps the session and subscription active when logout fails on the server", async () => {
    authenticated = true;
    logoutStatus = 500;
    renderAuth("/torrents");

    fireEvent.click(await screen.findByRole("button", { name: "Sign out everywhere" }));
    await waitFor(() => { expect(mock.toastError).toHaveBeenCalledWith("profile.push.logoutError"); });
    expect(screen.getByText(account.email)).toBeInTheDocument();
    expect(mock.unsubscribe).not.toHaveBeenCalled();
  });
});
