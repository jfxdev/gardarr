import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { CreateApiTokenModal } from "../CreateApiTokenModal";
import { expirationBounds, toExpiresOn } from "../expiration";
import { mockClipboard } from "./testUtils";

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

vi.mock("@/services/apiTokens", () => ({
  apiTokenService: { createToken: vi.fn() },
}));

vi.mock("@/components/ui/popover", () => ({
  Popover: ({ children }: { children: React.ReactNode }) => <div>{children}</div>,
  PopoverTrigger: ({ children }: { children: React.ReactNode }) => <div>{children}</div>,
  PopoverContent: ({ children }: { children: React.ReactNode }) => <div>{children}</div>,
}));

// The calendar stub exposes its bounds and lets the test pick (or clear) a date
vi.mock("@/components/ui/calendar", () => ({
  Calendar: ({ onSelect, disabled }: { onSelect: (date?: Date) => void; disabled: { before: Date; after: Date } }) => (
    <div>
      <span data-testid="calendar-min">{disabled.before.toDateString()}</span>
      <span data-testid="calendar-max">{disabled.after.toDateString()}</span>
      <button onClick={() => onSelect(new Date(2027, 0, 15))}>pick-date</button>
      <button onClick={() => onSelect(undefined)}>clear-date</button>
    </div>
  ),
}));

describe("CreateApiTokenModal", () => {
  beforeEach(() => {
    vi.clearAllMocks();
  });

  it("creates a token expiring one year ahead by default and shows it once", async () => {
    const { apiTokenService } = await import("@/services/apiTokens");
    vi.mocked(apiTokenService.createToken).mockResolvedValue({
      data: {
        id: "1",
        name: "automation",
        prefix: "gdr_abcdefgh",
        scope: "write",
        expires_at: "2027-12-13T00:00:00Z",
        expired: false,
        created_at: "2026-12-12T00:00:00Z",
        token: "gdr_plaintext-secret",
      },
    });
    const onCreated = vi.fn();

    render(<CreateApiTokenModal open onOpenChange={vi.fn()} onCreated={onCreated} />);

    const submit = screen.getByRole("button", { name: /profile.apiTokens.create$/ });
    expect(submit).toBeDisabled();

    fireEvent.change(screen.getByLabelText(/profile.apiTokens.name/), { target: { value: " automation " } });
    fireEvent.click(screen.getByRole("button", { name: "profile.apiTokens.scopes.write" }));
    fireEvent.click(submit);

    await waitFor(() => expect(apiTokenService.createToken).toHaveBeenCalled());
    expect(apiTokenService.createToken).toHaveBeenCalledWith({
      name: "automation",
      scope: "write",
      expires_on: toExpiresOn(expirationBounds().defaultDate),
    });

    expect(await screen.findByDisplayValue("gdr_plaintext-secret")).toBeInTheDocument();
    expect(screen.getByText(/claude mcp add --transport http gardarr .*\/v1\/mcp/)).toBeInTheDocument();
    expect(onCreated).toHaveBeenCalledWith(expect.objectContaining({ token: "gdr_plaintext-secret" }));
  });

  it("keeps the form open when creation fails", async () => {
    const { apiTokenService } = await import("@/services/apiTokens");
    const { toast } = await import("sonner");
    vi.mocked(apiTokenService.createToken).mockResolvedValue({ error: "expiration must be a date between tomorrow and 365 days from today" });

    render(<CreateApiTokenModal open onOpenChange={vi.fn()} onCreated={vi.fn()} />);
    fireEvent.change(screen.getByLabelText(/profile.apiTokens.name/), { target: { value: "ci" } });
    fireEvent.click(screen.getByRole("button", { name: /profile.apiTokens.create$/ }));

    await waitFor(() => expect(toast.error).toHaveBeenCalled());
    expect(screen.getByLabelText(/profile.apiTokens.name/)).toBeInTheDocument();
  });

  it("limits the calendar to tomorrow..one year ahead and sends the picked date", async () => {
    const { apiTokenService } = await import("@/services/apiTokens");
    vi.mocked(apiTokenService.createToken).mockResolvedValue({ error: "stop here" });
    const bounds = expirationBounds();

    render(<CreateApiTokenModal open onOpenChange={vi.fn()} onCreated={vi.fn()} />);

    expect(screen.getByTestId("calendar-min")).toHaveTextContent(bounds.min.toDateString());
    expect(screen.getByTestId("calendar-max")).toHaveTextContent(bounds.max.toDateString());

    fireEvent.click(screen.getByRole("button", { name: "pick-date" }));
    fireEvent.click(screen.getByRole("button", { name: "clear-date" }));
    fireEvent.change(screen.getByLabelText(/profile.apiTokens.name/), { target: { value: "ci" } });
    fireEvent.click(screen.getByRole("button", { name: /profile.apiTokens.create$/ }));

    await waitFor(() =>
      expect(apiTokenService.createToken).toHaveBeenCalledWith(expect.objectContaining({ expires_on: "2027-01-15" })),
    );
  });

  it("copies the token and the MCP command, then closes", async () => {
    const { apiTokenService } = await import("@/services/apiTokens");
    vi.mocked(apiTokenService.createToken).mockResolvedValue({
      data: {
        id: "1",
        name: "ci",
        prefix: "gdr_abcdefgh",
        scope: "read",
        expires_at: "2027-12-13T00:00:00Z",
        expired: false,
        created_at: "2026-12-12T00:00:00Z",
        token: "gdr_copy-me",
      },
    });
    const writeText = mockClipboard();
    const onOpenChange = vi.fn();

    render(<CreateApiTokenModal open onOpenChange={onOpenChange} onCreated={vi.fn()} />);
    fireEvent.change(screen.getByLabelText(/profile.apiTokens.name/), { target: { value: "ci" } });
    fireEvent.click(screen.getByRole("button", { name: /profile.apiTokens.create$/ }));
    await screen.findByDisplayValue("gdr_copy-me");

    const [copyToken, copyCommand] = screen.getAllByRole("button", { name: "profile.apiTokens.copy" });
    fireEvent.click(copyToken);
    await waitFor(() => expect(writeText).toHaveBeenCalledWith("gdr_copy-me"));
    expect(await screen.findByText("profile.apiTokens.copied")).toBeInTheDocument();

    fireEvent.click(copyCommand);
    await waitFor(() => expect(writeText).toHaveBeenLastCalledWith(expect.stringContaining("Bearer gdr_copy-me")));

    fireEvent.click(screen.getByRole("button", { name: "profile.apiTokens.done" }));
    expect(onOpenChange).toHaveBeenCalledWith(false);
  });

  it("cancels without creating", async () => {
    const { apiTokenService } = await import("@/services/apiTokens");
    const onOpenChange = vi.fn();

    render(<CreateApiTokenModal open onOpenChange={onOpenChange} onCreated={vi.fn()} />);
    fireEvent.click(screen.getByRole("button", { name: "common.cancel" }));

    expect(onOpenChange).toHaveBeenCalledWith(false);
    expect(apiTokenService.createToken).not.toHaveBeenCalled();
  });
});
