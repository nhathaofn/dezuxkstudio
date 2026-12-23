// @vitest-environment jsdom
import { it, expect } from "vitest";
import { fireEvent, render, waitFor } from "@testing-library/react";
import { useActionFeedback } from "./useActionFeedback";
it("reports a rejected or unavailable action and clears on retry", async () => {
  let tries = 0;
  function Probe() {
    const { run, feedback } = useActionFeedback();
    return (
      <>
        <button
          onClick={() =>
            void run(() => {
              tries++;
              if (tries === 1) return Promise.reject(new Error("failed"));
              if (tries === 2) throw Error("unavailable");
              return Promise.resolve();
            })
          }
        >
          try
        </button>
        {feedback}
      </>
    );
  }
  const v = render(<Probe />);
  for (let i = 0; i < 2; i++) {
    fireEvent.click(v.getByText("try"));
    await v.findByRole("alert");
  }
  fireEvent.click(v.getByText("try"));
  await waitFor(() => expect(v.queryByRole("alert")).toBeNull());
  expect(tries).toBe(3);
});
