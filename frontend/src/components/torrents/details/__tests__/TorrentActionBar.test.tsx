import { act, fireEvent, render, screen } from "@testing-library/react";
import { describe, expect, it, vi, beforeEach, afterEach } from "vitest";
import { TorrentActionBar } from "../TorrentActionBar";

vi.mock("react-i18next", () => ({
  useTranslation: () => ({
    t: (key: string, opts?: { defaultValue?: string }) => opts?.defaultValue ?? key,
  }),
}));

function openActions() {
  fireEvent.keyDown(screen.getByRole("button", { name: "torrents.actions" }), { key: "Enter" });
}

describe("TorrentActionBar queue priority controls", () => {
  it("renders nothing when no handlers are passed", () => {
    const { container } = render(<TorrentActionBar torrentId="task-1" status="DOWNLOADING" />);
    expect(container).toBeEmptyDOMElement();
  });

  it("does not render queue priority buttons when onQueuePriority is omitted", () => {
    render(<TorrentActionBar torrentId="task-1" status="DOWNLOADING" onPlay={() => {}} />);
    expect(screen.queryByLabelText("Move to top of queue")).not.toBeInTheDocument();
  });

  it("shows a primary start or stop command according to the torrent state", () => {
    const onPlay = vi.fn();
    const onPause = vi.fn();
    const { rerender } = render(<TorrentActionBar torrentId="task-1" status="DOWNLOADING" onPlay={onPlay} onPause={onPause} />);
    fireEvent.click(screen.getByRole("button", { name: "torrents.stop" }));
    expect(onPause).toHaveBeenCalledWith("task-1");
    expect(screen.queryByRole("button", { name: "torrents.start" })).not.toBeInTheDocument();

    rerender(<TorrentActionBar torrentId="task-1" status="PAUSED_DOWNLOAD" onPlay={onPlay} onPause={onPause} />);
    fireEvent.click(screen.getByRole("button", { name: "torrents.start" }));
    expect(onPlay).toHaveBeenCalledWith("task-1");
  });

  it("calls onQueuePriority with the right action for each button", () => {
    const onQueuePriority = vi.fn();
    render(<TorrentActionBar torrentId="task-1" status="DOWNLOADING" onQueuePriority={onQueuePriority} />);
    openActions();

    fireEvent.click(screen.getByRole("menuitem", { name: "Move to top of queue" }));
    fireEvent.click(screen.getByRole("menuitem", { name: "Move up in queue" }));
    fireEvent.click(screen.getByRole("menuitem", { name: "Move down in queue" }));
    fireEvent.click(screen.getByRole("menuitem", { name: "Move to bottom of queue" }));

    expect(onQueuePriority).toHaveBeenNthCalledWith(1, "task-1", "top");
    expect(onQueuePriority).toHaveBeenNthCalledWith(2, "task-1", "up");
    expect(onQueuePriority).toHaveBeenNthCalledWith(3, "task-1", "down");
    expect(onQueuePriority).toHaveBeenNthCalledWith(4, "task-1", "bottom");
  });
});

describe("TorrentActionBar queue priority pulse feedback", () => {
  beforeEach(() => {
    vi.useFakeTimers();
  });

  afterEach(() => {
    vi.useRealTimers();
  });

  it("pulses the clicked button's icon and clears it after the animation window", () => {
    render(<TorrentActionBar torrentId="task-1" status="DOWNLOADING" onQueuePriority={() => {}} />);
    openActions();

    const topButton = screen.getByRole("menuitem", { name: "Move to top of queue" });
    const icon = topButton.querySelector("svg");
    expect(icon).not.toHaveClass("animate-bounce");

    act(() => { fireEvent.click(topButton); });
    expect(topButton.querySelector("svg")).toHaveClass("animate-bounce");

    act(() => { vi.advanceTimersByTime(600); });
    expect(topButton.querySelector("svg")).not.toHaveClass("animate-bounce");
  });

  it("only pulses the clicked direction, not the other queue buttons", () => {
    render(<TorrentActionBar torrentId="task-1" status="DOWNLOADING" onQueuePriority={() => {}} />);
    openActions();

    act(() => { fireEvent.click(screen.getByRole("menuitem", { name: "Move to top of queue" })); });

    expect(screen.getByRole("menuitem", { name: "Move to top of queue" }).querySelector("svg")).toHaveClass("animate-bounce");
    expect(screen.getByRole("menuitem", { name: "Move up in queue" }).querySelector("svg")).not.toHaveClass("animate-bounce");
    expect(screen.getByRole("menuitem", { name: "Move down in queue" }).querySelector("svg")).not.toHaveClass("animate-bounce");
    expect(screen.getByRole("menuitem", { name: "Move to bottom of queue" }).querySelector("svg")).not.toHaveClass("animate-bounce");
  });
});
