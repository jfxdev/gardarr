import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { CreateApiTokenModal } from "../CreateApiTokenModal";
import { expirationBounds, toExpiresOn } from "../expiration";
import type { CreatedApiToken } from "@/types/apiToken";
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

const serviceMock = vi.hoisted(() => ({ createToken: vi.fn(), getExpirationBounds: vi.fn() }));

vi.mock("@/services/apiTokens", () => ({ apiTokenService: serviceMock }));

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
      <button onClick={() => { onSelect(new Date(2027, 0, 15)); }}>pick-date</button>
      <button onClick={() => { onSelect(undefined); }}>clear-date</button>
    </div>
  ),
}));

// Server bounds deliberately differ from the browser's own computation
const serverBounds = { min_date: "2030-03-02", max_date: "2031-03-01", default_date: "2031-03-01" };

const createdToken: CreatedApiToken = {
  id: "1",
  name: "automation",
  prefix: "gdr_abcdefgh",
  scope: "write",
  expires_at: "2031-03-02T00:00:00Z",
  expired: false,
  created_at: "2030-03-01T00:00:00Z",
  token: "gdr_plaintext-secret",
};

async function fillAndSubmit(name = "automation") {
  const submit = await screen.findByRole("button", { name: /profile.apiTokens.create$/ });
  fireEvent.change(screen.getByLabelText(/profile.apiTokens.name/), { target: { value: name } });
  await waitFor(() => { expect(submit).toBeEnabled(); });
  fireEvent.click(submit);
}

describe("CreateApiTokenModal", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    vi.mocked(serviceMock.getExpirationBounds).mockResolvedValue({ data: serverBounds });
  });

  it("defaults to the server's one-year date and shows the token once", async () => {
    vi.mocked(serviceMock.createToken).mockResolvedValue({ data: createdToken });
    const onCreated = vi.fn();

    render(<CreateApiTokenModal open onOpenChange={vi.fn()} onCreated={onCreated} />);

    expect(screen.getByRole("button", { name: /profile.apiTokens.create$/ })).toBeDisabled();
    fireEvent.click(screen.getByRole("button", { name: "profile.apiTokens.scopes.write" }));
    await fillAndSubmit(" automation ");

    await waitFor(() => {
      expect(serviceMock.createToken).toHaveBeenCalledWith({ name: "automation", scope: "write", expires_on: "2031-03-01" });
    });
    expect(await screen.findByDisplayValue("gdr_plaintext-secret")).toBeInTheDocument();
    expect(screen.getByText(/claude mcp add --transport http gardarr .*\/v1\/mcp/)).toBeInTheDocument();
    expect(onCreated).toHaveBeenCalledWith(expect.objectContaining({ token: "gdr_plaintext-secret" }));
  });

  it("limits the calendar to the server's bounds", async () => {
    vi.mocked(serviceMock.createToken).mockResolvedValue({ error: "stop here" });

    render(<CreateApiTokenModal open onOpenChange={vi.fn()} onCreated={vi.fn()} />);

    await waitFor(() => { expect(screen.getByTestId("calendar-min")).toHaveTextContent(new Date(2030, 2, 2).toDateString()); });
    expect(screen.getByTestId("calendar-max")).toHaveTextContent(new Date(2031, 2, 1).toDateString());

    fireEvent.click(screen.getByRole("button", { name: "pick-date" }));
    fireEvent.click(screen.getByRole("button", { name: "clear-date" }));
    await fillAndSubmit("ci");

    await waitFor(() => {
      expect(serviceMock.createToken).toHaveBeenCalledWith(expect.objectContaining({ expires_on: "2027-01-15" }));
    });
  });

  it("falls back to browser-computed bounds when the server bounds fail", async () => {
    vi.mocked(serviceMock.getExpirationBounds).mockResolvedValue({ error: "offline" });
    vi.mocked(serviceMock.createToken).mockResolvedValue({ error: "stop here" });

    render(<CreateApiTokenModal open onOpenChange={vi.fn()} onCreated={vi.fn()} />);
    await fillAndSubmit("ci");

    await waitFor(() => {
      expect(serviceMock.createToken).toHaveBeenCalledWith(expect.objectContaining({ expires_on: toExpiresOn(expirationBounds().defaultDate) }));
    });
  });

  it("keeps the form open when creation fails", async () => {
    const { toast } = await import("sonner");
    vi.mocked(serviceMock.createToken).mockResolvedValue({ error: "expiration must be a date between tomorrow and 365 days from today" });

    render(<CreateApiTokenModal open onOpenChange={vi.fn()} onCreated={vi.fn()} />);
    await fillAndSubmit("ci");

    await waitFor(() => { expect(toast.error).toHaveBeenCalled(); });
    expect(screen.getByLabelText(/profile.apiTokens.name/)).toBeInTheDocument();
  });

  it("cannot be dismissed while the token is being created", async () => {
    let resolveCreate: (value: { data: CreatedApiToken }) => void = () => undefined;
    vi.mocked(serviceMock.createToken).mockReturnValue(new Promise((resolve) => { resolveCreate = resolve; }));
    const onOpenChange = vi.fn();

    render(<CreateApiTokenModal open onOpenChange={onOpenChange} onCreated={vi.fn()} />);
    await fillAndSubmit("ci");

    const cancel = screen.getByRole("button", { name: "common.cancel" });
    await waitFor(() => { expect(cancel).toBeDisabled(); });
    fireEvent.click(cancel);
    expect(onOpenChange).not.toHaveBeenCalled();

    resolveCreate({ data: createdToken });
    expect(await screen.findByDisplayValue("gdr_plaintext-secret")).toBeInTheDocument();
  });

  it("copies the token and the MCP command, then closes", async () => {
    vi.mocked(serviceMock.createToken).mockResolvedValue({ data: { ...createdToken, token: "gdr_copy-me" } });
    const writeText = mockClipboard();
    const onOpenChange = vi.fn();

    render(<CreateApiTokenModal open onOpenChange={onOpenChange} onCreated={vi.fn()} />);
    await fillAndSubmit("ci");
    await screen.findByDisplayValue("gdr_copy-me");

    const [copyToken, copyCommand] = screen.getAllByRole("button", { name: "profile.apiTokens.copy" });
    fireEvent.click(copyToken);
    await waitFor(() => { expect(writeText).toHaveBeenCalledWith("gdr_copy-me"); });
    expect(await screen.findByText("profile.apiTokens.copied")).toBeInTheDocument();

    fireEvent.click(copyCommand);
    await waitFor(() => { expect(writeText).toHaveBeenLastCalledWith(expect.stringContaining("Bearer gdr_copy-me")); });

    fireEvent.click(screen.getByRole("button", { name: "profile.apiTokens.done" }));
    expect(onOpenChange).toHaveBeenCalledWith(false);
  });

  it("tells the user when copying fails", async () => {
    const { toast } = await import("sonner");
    vi.mocked(serviceMock.createToken).mockResolvedValue({ data: createdToken });
    const writeText = mockClipboard();
    writeText.mockRejectedValue(new Error("denied"));
    vi.spyOn(console, "error").mockImplementation(() => undefined);

    render(<CreateApiTokenModal open onOpenChange={vi.fn()} onCreated={vi.fn()} />);
    await fillAndSubmit("ci");
    await screen.findByDisplayValue("gdr_plaintext-secret");

    fireEvent.click(screen.getAllByRole("button", { name: "profile.apiTokens.copy" })[0]);
    await waitFor(() => { expect(toast.error).toHaveBeenCalledWith("profile.apiTokens.copyError"); });
    expect(screen.queryByText("profile.apiTokens.copied")).not.toBeInTheDocument();
  });

  it("cancels without creating", async () => {
    const onOpenChange = vi.fn();

    render(<CreateApiTokenModal open onOpenChange={onOpenChange} onCreated={vi.fn()} />);
    fireEvent.click(await screen.findByRole("button", { name: "common.cancel" }));

    expect(onOpenChange).toHaveBeenCalledWith(false);
    expect(serviceMock.createToken).not.toHaveBeenCalled();
  });
});
