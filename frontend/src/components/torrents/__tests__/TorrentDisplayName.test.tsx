import { render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { TorrentDisplayName } from "../shared";
import type { TorrentListItem } from "../types";

// A stable reference, like the app's translator
function translate(key: string) {
  return key;
}

vi.mock("react-i18next", () => ({
  useTranslation: () => ({ t: translate }),
}));

function torrent(tags: string[]): TorrentListItem {
  return { id: "abc", name: "Ubuntu ISO", tags } as TorrentListItem;
}

describe("TorrentDisplayName", () => {
  it("shows the name alone for a healthy torrent", () => {
    render(<TorrentDisplayName torrent={torrent(["movies"])} />);

    expect(screen.getByText("Ubuntu ISO")).toBeInTheDocument();
    expect(screen.queryByTestId("torrent-issue-marker")).not.toBeInTheDocument();
  });

  it("marks a torrent the detector tagged, naming the reasons", () => {
    render(<TorrentDisplayName torrent={torrent(["issue::stalled", "issue::no_sources"])} />);

    expect(screen.getByText("Ubuntu ISO")).toBeInTheDocument();
    expect(screen.getByTestId("torrent-issue-marker")).toHaveAttribute(
      "title",
      "settings.cleanup.issues.reasons.stalled, settings.cleanup.issues.reasons.no_sources",
    );
  });
});
