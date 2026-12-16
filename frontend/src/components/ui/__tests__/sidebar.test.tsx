import { fireEvent, render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { Sidebar, SidebarProvider, SidebarTrigger } from "../sidebar";

vi.mock("@/hooks/use-mobile", () => ({ useIsMobile: () => true }));

describe("Sidebar on mobile", () => {
  it("passes className to the drawer so callers can pad it for the safe area", () => {
    render(
      <SidebarProvider>
        <SidebarTrigger />
        <Sidebar className="max-md:pt-[env(safe-area-inset-top)]">
          <span>menu</span>
        </Sidebar>
      </SidebarProvider>,
    );

    fireEvent.click(screen.getByRole("button", { name: "Toggle Sidebar" }));
    const drawer = screen.getByText("menu").closest("[data-mobile='true']");
    expect(drawer?.className).toContain("max-md:pt-[env(safe-area-inset-top)]");
    expect(drawer?.className).toContain("bg-sidebar");
  });
});
