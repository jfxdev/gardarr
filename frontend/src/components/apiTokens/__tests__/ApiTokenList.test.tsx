import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { ApiTokenList } from "../ApiTokenList";
import { makeToken, translate } from "./testUtils";

vi.mock("react-i18next", () => ({
  useTranslation: () => ({ t: translate, i18n: { language: "en-US" } }),
}));

vi.mock("@/components/ui/dialog", async () => (await import("./testUtils")).dialogMock);

describe("ApiTokenList", () => {
  it("shows a loading state", () => {
    render(<ApiTokenList tokens={[]} isLoading emptyMessage="empty" onRevoke={vi.fn()} />);
    expect(screen.getByText("common.loading")).toBeInTheDocument();
  });

  it("shows owner, scope, expiry and last use details", () => {
    render(
      <ApiTokenList
        tokens={[
          makeToken({
            scope: "write",
            expired: true,
            last_used_at: "2026-12-12T10:00:00Z",
            last_used_ip: "10.0.0.5",
            owner: { uuid: "u1", username: "", email: "alice@example.com" },
          }),
          makeToken({ id: "token-2", name: "ci", owner: { uuid: "u2", username: "bob", email: "bob@example.com" } }),
        ]}
        isLoading={false}
        emptyMessage="empty"
        showOwner
        onRevoke={vi.fn()}
      />,
    );

    expect(screen.getByText("profile.apiTokens.scopes.write")).toBeInTheDocument();
    expect(screen.getByText("profile.apiTokens.expired")).toBeInTheDocument();
    expect(screen.getByText(/alice@example.com/)).toBeInTheDocument();
    expect(screen.getByText(/bob$/)).toBeInTheDocument();
    expect(screen.getByText(/10\.0\.0\.5/)).toBeInTheDocument();
    expect(screen.getByText(/profile.apiTokens.neverUsed/)).toBeInTheDocument();
  });

  it("hides owners unless requested", () => {
    render(
      <ApiTokenList
        tokens={[makeToken({ owner: { uuid: "u1", username: "alice", email: "alice@example.com" } })]}
        isLoading={false}
        emptyMessage="empty"
        onRevoke={vi.fn()}
      />,
    );
    expect(screen.queryByText(/settings.apiTokens.owner/)).not.toBeInTheDocument();
  });

  it("cancels a revoke without calling the handler", () => {
    const onRevoke = vi.fn();
    render(<ApiTokenList tokens={[makeToken()]} isLoading={false} emptyMessage="empty" onRevoke={onRevoke} />);

    fireEvent.click(screen.getByRole("button", { name: "profile.apiTokens.revoke" }));
    expect(screen.getByText("profile.apiTokens.confirmRevokeDescription:home-assistant")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "common.cancel" }));
    expect(screen.queryByText("profile.apiTokens.confirmRevokeTitle")).not.toBeInTheDocument();
    expect(onRevoke).not.toHaveBeenCalled();
  });

  it("revokes after confirmation", async () => {
    const onRevoke = vi.fn().mockResolvedValue(undefined);
    const token = makeToken();
    render(<ApiTokenList tokens={[token]} isLoading={false} emptyMessage="empty" onRevoke={onRevoke} />);

    fireEvent.click(screen.getByRole("button", { name: "profile.apiTokens.revoke" }));
    const buttons = screen.getAllByRole("button", { name: "profile.apiTokens.revoke" });
    fireEvent.click(buttons[buttons.length - 1]);

    await waitFor(() => { expect(onRevoke).toHaveBeenCalledWith(token); });
    await waitFor(() => { expect(screen.queryByText("profile.apiTokens.confirmRevokeTitle")).not.toBeInTheDocument(); });
  });
});
