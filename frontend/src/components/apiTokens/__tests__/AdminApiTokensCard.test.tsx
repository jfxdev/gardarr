import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { AdminApiTokensCard } from "../AdminApiTokensCard";
import { makeToken, translate } from "./testUtils";

vi.mock("sonner", () => ({
  toast: { success: vi.fn(), error: vi.fn() },
}));

vi.mock("react-i18next", () => ({
  useTranslation: () => ({ t: translate, i18n: { language: "en-US" } }),
}));

vi.mock("@/components/ui/dialog", async () => (await import("./testUtils")).dialogMock);

vi.mock("@/services/apiTokens", () => ({
  apiTokenService: { listAllTokens: vi.fn(), revokeAnyToken: vi.fn() },
}));

const owned = makeToken({ owner: { uuid: "u1", username: "alice", email: "alice@example.com" } });

async function revokeFirst() {
  fireEvent.click(await screen.findByRole("button", { name: "profile.apiTokens.revoke" }));
  const buttons = screen.getAllByRole("button", { name: "profile.apiTokens.revoke" });
  fireEvent.click(buttons[buttons.length - 1]);
}

describe("AdminApiTokensCard", () => {
  beforeEach(() => {
    vi.clearAllMocks();
  });

  it("lists every token with its owner and revokes through the admin endpoint", async () => {
    const { apiTokenService } = await import("@/services/apiTokens");
    const { toast } = await import("sonner");
    vi.mocked(apiTokenService.listAllTokens).mockResolvedValue({ data: [owned] });
    vi.mocked(apiTokenService.revokeAnyToken).mockResolvedValue({ data: null });

    render(<AdminApiTokensCard />);

    expect(await screen.findByText(/alice$/)).toBeInTheDocument();
    await revokeFirst();

    await waitFor(() => expect(apiTokenService.revokeAnyToken).toHaveBeenCalledWith("token-1"));
    await waitFor(() => expect(screen.getByText("settings.apiTokens.empty")).toBeInTheDocument());
    expect(toast.success).toHaveBeenCalledWith("profile.apiTokens.revokeSuccess");
  });

  it("reports load and revoke failures", async () => {
    const { apiTokenService } = await import("@/services/apiTokens");
    const { toast } = await import("sonner");
    vi.mocked(apiTokenService.listAllTokens).mockResolvedValue({ error: "boom" });

    const { unmount } = render(<AdminApiTokensCard />);
    await waitFor(() => expect(toast.error).toHaveBeenCalledWith("profile.apiTokens.loadError"));
    unmount();

    vi.mocked(apiTokenService.listAllTokens).mockResolvedValue({ data: [owned] });
    vi.mocked(apiTokenService.revokeAnyToken).mockResolvedValue({ error: "boom" });
    render(<AdminApiTokensCard />);
    await revokeFirst();

    await waitFor(() => expect(toast.error).toHaveBeenCalledWith("profile.apiTokens.revokeError"));
    expect(screen.getByText(/alice$/)).toBeInTheDocument();
  });
});
