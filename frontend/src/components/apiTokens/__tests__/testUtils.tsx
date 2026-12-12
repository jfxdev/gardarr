import { vi } from "vitest";
import type { ApiToken } from "@/types/apiToken";

/** Stable translate function: returns the key, interpolating {{name}} when given */
export function translate(key: string, opts?: Record<string, unknown>) {
  return typeof opts?.name === "string" ? `${key}:${opts.name}` : key;
}

export const dialogMock = {
  Dialog: ({ children, open }: { children: React.ReactNode; open: boolean }) => (open ? <div>{children}</div> : null),
  DialogContent: ({ children }: { children: React.ReactNode }) => <div>{children}</div>,
  DialogHeader: ({ children }: { children: React.ReactNode }) => <div>{children}</div>,
  DialogTitle: ({ children }: { children: React.ReactNode }) => <div>{children}</div>,
  DialogDescription: ({ children }: { children: React.ReactNode }) => <div>{children}</div>,
  DialogFooter: ({ children }: { children: React.ReactNode }) => <div>{children}</div>,
};

export function makeToken(overrides: Partial<ApiToken> = {}): ApiToken {
  return {
    id: "token-1",
    name: "home-assistant",
    prefix: "gdr_abcdefgh",
    scope: "read",
    expires_at: "2027-12-13T00:00:00Z",
    expired: false,
    created_at: "2026-12-12T00:00:00Z",
    ...overrides,
  };
}

export function mockClipboard() {
  const writeText = vi.fn().mockResolvedValue(undefined);
  Object.defineProperty(navigator, "clipboard", { value: { writeText }, configurable: true });
  return writeText;
}
