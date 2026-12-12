import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { ApiTokensTab } from "../ApiTokensTab";
import type { ApiToken } from "@/types/apiToken";

vi.mock("sonner", () => ({
  toast: { success: vi.fn(), error: vi.fn() },
}));

function translate(key: string) {
  return key;
}

vi.mock("react-i18next", () => ({
  useTranslation: () => ({ t: translate, i18n: { language: "en-US" } }),
}));

vi.mock("@/components/ui/dialog", () => ({
  Dialog: ({ children, open }: { children: React.ReactNode; open: boolean }) => (open ? <div>{children}</div> : null),
  DialogContent: ({ children }: { children: React.ReactNode }) => <div>{children}</div>,
  DialogHeader: ({ children }: { children: React.ReactNode }) => <div>{children}</div>,
  DialogTitle: ({ children }: { children: React.ReactNode }) => <div>{children}</div>,
  DialogDescription: ({ children }: { children: React.ReactNode }) => <div>{children}</div>,
  DialogFooter: ({ children }: { children: React.ReactNode }) => <div>{children}</div>,
}));

vi.mock("../CreateApiTokenModal", () => ({
  CreateApiTokenModal: () => null,
}));

vi.mock("@/services/apiTokens", () => ({
  apiTokenService: { listTokens: vi.fn(), revokeToken: vi.fn() },
  withoutSecret: vi.fn(),
}));

const token: ApiToken = {
  id: "token-1",
  name: "home-assistant",
  prefix: "gdr_abcdefgh",
  scope: "read",
  expires_at: "2027-12-13T00:00:00Z",
  expired: false,
  created_at: "2026-12-12T00:00:00Z",
};

describe("ApiTokensTab", () => {
  beforeEach(() => {
    vi.clearAllMocks();
  });

  it("lists tokens and revokes one after confirmation", async () => {
    const { apiTokenService } = await import("@/services/apiTokens");
    vi.mocked(apiTokenService.listTokens).mockResolvedValue({ data: [token] });
    vi.mocked(apiTokenService.revokeToken).mockResolvedValue({ data: null });

    render(<ApiTokensTab />);

    expect(await screen.findByText("home-assistant")).toBeInTheDocument();
    expect(screen.getByText("profile.apiTokens.neverUsed", { exact: false })).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "profile.apiTokens.revoke" }));
    expect(screen.getByText("profile.apiTokens.confirmRevokeTitle")).toBeInTheDocument();

    const buttons = screen.getAllByRole("button", { name: "profile.apiTokens.revoke" });
    fireEvent.click(buttons[buttons.length - 1]);

    await waitFor(() => expect(apiTokenService.revokeToken).toHaveBeenCalledWith("token-1"));
    await waitFor(() => expect(screen.queryByText("home-assistant")).not.toBeInTheDocument());
  });

  it("shows the empty state", async () => {
    const { apiTokenService } = await import("@/services/apiTokens");
    vi.mocked(apiTokenService.listTokens).mockResolvedValue({ data: [] });

    render(<ApiTokensTab />);

    expect(await screen.findByText("profile.apiTokens.empty")).toBeInTheDocument();
  });
});
