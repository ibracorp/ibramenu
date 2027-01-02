import { act, cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, test } from "vitest";
import { because, Outcome, outcomeOf, useOutcome, type OutcomeWords } from "./Outcome";

afterEach(cleanup);

const words: OutcomeWords = { working: "Restarting proxy…", done: "Restarted proxy", failed: "Couldn't restart proxy" };

test("something that is going on is announced and has the spinner", () => {
  render(<Outcome outcome={{ state: "working", text: "Restarting proxy…" }} />);
  const line = screen.getByRole("status");
  expect(line.textContent).toBe("Restarting proxy…");
  expect(line.classList.contains("working")).toBe(true);
});

test("a finished line is announced without a spinner, and can be dismissed", () => {
  let closed = 0;
  render(<Outcome outcome={{ state: "done", text: "Restarted proxy" }} onClose={() => closed++} />);
  const line = screen.getByRole("status");
  // The button is not part of what is read out.
  expect(line.textContent).toBe("Restarted proxy");
  expect(line.classList.contains("working")).toBe(false);
  expect(line.closest(".working")).toBeNull();
  fireEvent.click(screen.getByRole("button", { name: "Dismiss" }));
  expect(closed).toBe(1);
});

test("a failure is an alert, with the output behind Show output", () => {
  render(<Outcome outcome={{ state: "failed", text: "Couldn't restart proxy: exit status 1", output: "unit proxy.service not found" }} />);
  expect(screen.getByRole("alert").textContent).toBe("Couldn't restart proxy: exit status 1");
  expect(screen.getByText("Show output").closest("details")?.querySelector("pre")?.textContent).toBe("unit proxy.service not found");
  // Nothing to dismiss when the page gave no way to.
  expect(screen.queryByRole("button", { name: "Dismiss" })).toBeNull();
});

test("nothing is shown while there is nothing to say", () => {
  const { container } = render(<Outcome />);
  expect(container.innerHTML).toBe("");
});

test("a job's state becomes the right line", () => {
  expect(outcomeOf({ state: "queued" }, words)).toEqual({ state: "working", text: "Restarting proxy…" });
  expect(outcomeOf({ state: "running" }, words)).toEqual({ state: "working", text: "Restarting proxy…" });
  expect(outcomeOf({ state: "ok", detail: "took 2 s" }, words)).toEqual({ state: "done", text: "Restarted proxy" });
  expect(outcomeOf({ state: "failed", detail: "it is locked", output: "lock held" }, words)).toEqual({
    state: "failed", text: "Couldn't restart proxy: it is locked", output: "lock held",
  });
  expect(outcomeOf({ state: "unknown", detail: "IBRAMENU was restarted." }, words).text).toBe("IBRAMENU couldn't find out how this ended. IBRAMENU was restarted.");
  expect(because("Couldn't restart proxy")).toBe("Couldn't restart proxy.");
  expect(because("Couldn't restart proxy", "  ")).toBe("Couldn't restart proxy.");
});

function Save({ action }: { action: () => Promise<void> }) {
  const saved = useOutcome();
  return (
    <>
      <button type="button" aria-disabled={saved.busy} onClick={() => void saved.run(words, action)}>
        Restart
      </button>
      {saved.line}
    </>
  );
}

test("one button says working, then done, and the line goes when dismissed", async () => {
  let finish = () => {};
  render(<Save action={() => new Promise<void>((resolve) => (finish = resolve))} />);
  fireEvent.click(screen.getByRole("button", { name: "Restart" }));
  expect(screen.getByRole("status").textContent).toBe("Restarting proxy…");
  expect(screen.getByRole("button", { name: "Restart" }).getAttribute("aria-disabled")).toBe("true");
  await act(async () => finish());
  expect(screen.getByRole("status").textContent).toBe("Restarted proxy");
  fireEvent.click(screen.getByRole("button", { name: "Dismiss" }));
  expect(screen.queryByRole("status")).toBeNull();
});

test("one button says why it failed", async () => {
  render(<Save action={() => Promise.reject(new Error("The server isn't connected."))} />);
  fireEvent.click(screen.getByRole("button", { name: "Restart" }));
  expect((await screen.findByRole("alert")).textContent).toBe("Couldn't restart proxy: The server isn't connected.");
});
