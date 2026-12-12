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

const createdBase = {
  prefix: "gdr_zzzzzzzz",
  scope: "write",
  expires_at: "2027-12-13T00:00:00Z",
  expired: false,
  created_at: "2026-12-12T00:00:00Z",
  token: "gdr_secret",
};

vi.mock("../CreateApiTokenModal", () => ({
  CreateApiTokenModal: ({ open, onCreated }: { open: boolean; onCreated: (token: unknown) => void }) =>
    open ? (
      <div>
        <button onClick={() => { onCreated({ ...createdBase, id: "token-2", name: "new-token" }); }}>submit-create</button>
        <button onClick={() => { onCreated({ ...createdBase, id: "token-1", name: "home-assistant" }); }}>submit-existing</button>
      </div>
    ) : null,
}));

// Records every token list handed to ApiTokenList, to inspect parent state
const listProps = vi.hoisted(() => ({ tokens: [] as Record<string, unknown>[][] }));

vi.mock("../ApiTokenList", async (importOriginal) => {
  const actual = await importOriginal<typeof import("../ApiTokenList")>();
  return {
    ApiTokenList: (props: Parameters<typeof actual.ApiTokenList>[0]) => {
      listProps.tokens.push(props.tokens as unknown as Record<string, unknown>[]);
      return <actual.ApiTokenList {...props} />;
    },
  };
});

const serviceMock = vi.hoisted(() => ({ listTokens: vi.fn(), revokeToken: vi.fn() }));

vi.mock("@/services/apiTokens", async () => ({
  apiTokenService: serviceMock,
  withoutSecret: (await vi.importActual<typeof import("@/services/apiTokens")>("@/services/apiTokens")).withoutSecret,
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
    listProps.tokens = [];
  });

  it("lists tokens and revokes one after confirmation", async () => {
    vi.mocked(serviceMock.listTokens).mockResolvedValue({ data: [token] });
    vi.mocked(serviceMock.revokeToken).mockResolvedValue({ data: null });

    render(<ApiTokensTab />);

    expect(await screen.findByText("home-assistant")).toBeInTheDocument();
    expect(screen.getByText("profile.apiTokens.neverUsed", { exact: false })).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "profile.apiTokens.revoke" }));
    expect(screen.getByText("profile.apiTokens.confirmRevokeTitle")).toBeInTheDocument();

    const buttons = screen.getAllByRole("button", { name: "profile.apiTokens.revoke" });
    fireEvent.click(buttons[buttons.length - 1]);

    await waitFor(() => { expect(serviceMock.revokeToken).toHaveBeenCalledWith("token-1"); });
    await waitFor(() => { expect(screen.queryByText("home-assistant")).not.toBeInTheDocument(); });
  });

  it("shows the empty state", async () => {
    vi.mocked(serviceMock.listTokens).mockResolvedValue({ data: [] });

    render(<ApiTokensTab />);

    expect(await screen.findByText("profile.apiTokens.empty")).toBeInTheDocument();
  });

  it("adds a newly created token to the list without its secret", async () => {
    vi.mocked(serviceMock.listTokens).mockResolvedValue({ data: [] });

    render(<ApiTokensTab />);
    await screen.findByText("profile.apiTokens.empty");

    fireEvent.click(screen.getByRole("button", { name: "profile.apiTokens.create" }));
    fireEvent.click(screen.getByRole("button", { name: "submit-create" }));

    expect(await screen.findByText("new-token")).toBeInTheDocument();
    const latest = listProps.tokens[listProps.tokens.length - 1];
    expect(latest).toHaveLength(1);
    expect(latest[0]).not.toHaveProperty("token");
  });

  it("does not duplicate a token that is already listed", async () => {
    vi.mocked(serviceMock.listTokens).mockResolvedValue({ data: [token] });

    render(<ApiTokensTab />);
    await screen.findByText("home-assistant");

    fireEvent.click(screen.getByRole("button", { name: "profile.apiTokens.create" }));
    fireEvent.click(screen.getByRole("button", { name: "submit-existing" }));

    await waitFor(() => { expect(screen.getAllByText("home-assistant")).toHaveLength(1); });
  });

  it("only allows creating once the list has loaded", async () => {
    let resolveList: (value: { data: ApiToken[] }) => void = () => undefined;
    vi.mocked(serviceMock.listTokens).mockReturnValue(new Promise((resolve) => { resolveList = resolve; }));

    render(<ApiTokensTab />);
    const create = screen.getByRole("button", { name: "profile.apiTokens.create" });
    expect(create).toBeDisabled();

    resolveList({ data: [] });
    await waitFor(() => { expect(create).toBeEnabled(); });
  });

  it("reports load and revoke failures", async () => {
    const { toast } = await import("sonner");
    vi.mocked(serviceMock.listTokens).mockResolvedValue({ error: "boom" });

    const { unmount } = render(<ApiTokensTab />);
    await waitFor(() => { expect(toast.error).toHaveBeenCalledWith("profile.apiTokens.loadError"); });
    unmount();

    vi.mocked(serviceMock.listTokens).mockResolvedValue({ data: [token] });
    vi.mocked(serviceMock.revokeToken).mockResolvedValue({ error: "boom" });
    render(<ApiTokensTab />);
    fireEvent.click(await screen.findByRole("button", { name: "profile.apiTokens.revoke" }));
    const buttons = screen.getAllByRole("button", { name: "profile.apiTokens.revoke" });
    fireEvent.click(buttons[buttons.length - 1]);

    await waitFor(() => { expect(toast.error).toHaveBeenCalledWith("profile.apiTokens.revokeError"); });
    expect(screen.getByText("home-assistant")).toBeInTheDocument();
  });
});
