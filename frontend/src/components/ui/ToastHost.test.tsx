// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, cleanup, fireEvent, render, screen } from "@testing-library/react";
import { ToastHost } from "./ToastHost";
import { toast, useToastStore } from "./useToastStore";

describe("ToastHost & useToastStore", () => {
  beforeEach(() => {
    vi.useFakeTimers();
    useToastStore.getState().clear();
  });

  afterEach(() => {
    cleanup();
    useToastStore.getState().clear();
    vi.useRealTimers();
  });

  it("renders toast messages, runs action callback, and auto-dismisses", () => {
    const onUndo = vi.fn();
    render(<ToastHost />);

    act(() => {
      toast.success("Saved settings", {
        action: { label: "Undo", onClick: onUndo },
        durationMs: 2000,
      });
    });

    expect(screen.getByRole("status").textContent).toContain("Saved settings");

    fireEvent.click(screen.getByRole("button", { name: "Undo" }));
    expect(onUndo).toHaveBeenCalledTimes(1);
    expect(useToastStore.getState().items).toHaveLength(0);

    act(() => {
      toast.info("Auto dismiss me", { durationMs: 1500 });
    });
    expect(useToastStore.getState().items).toHaveLength(1);

    act(() => {
      vi.advanceTimersByTime(1500);
    });
    expect(useToastStore.getState().items).toHaveLength(0);
  });

  it("caps visible toasts at 4 items", () => {
    act(() => {
      for (let i = 1; i <= 6; i++) toast.info(`Toast ${i}`);
    });
    const messages = useToastStore.getState().items.map((t) => t.message);
    expect(messages).toEqual(["Toast 3", "Toast 4", "Toast 5", "Toast 6"]);
  });
});
