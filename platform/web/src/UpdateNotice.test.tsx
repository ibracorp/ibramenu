import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { App } from "./App";
import { UpdateNotice, updateGuide } from "./UpdateNotice";

afterEach(() => {
  cleanup();
  window.localStorage.clear();
  window.history.pushState(null, "", "/");
  vi.unstubAllGlobals();
});

const update = { version: "3.0.0-preview.2", url: "https://github.com/ibracorp/ibramenu/releases/tag/v3.0.0-preview.2" };

test("tells about a newer version, with the release notes and the guide", () => {
  render(<UpdateNotice update={update} />);
  expect(screen.getByRole("note").textContent).toContain("IBRAMENU 3.0.0-preview.2 is available.");
  expect(screen.getByRole("link", { name: "What's new" }).getAttribute("href")).toBe(update.url);
  expect(screen.getByRole("link", { name: "How to update" }).getAttribute("href")).toBe(updateGuide);
});

test("stays hidden until the next version comes out", () => {
  const first = render(<UpdateNotice update={update} />);
  fireEvent.click(screen.getByRole("button", { name: "Hide" }));
  expect(screen.queryByRole("note")).toBeNull();
  first.unmount();

  // Still hidden after the page is loaded again.
  const again = render(<UpdateNotice update={update} />);
  expect(screen.queryByRole("note")).toBeNull();
  again.unmount();

  render(<UpdateNotice update={{ ...update, version: "3.0.0-preview.3" }} />);
  expect(screen.getByRole("note").textContent).toContain("IBRAMENU 3.0.0-preview.3 is available.");
});

test("the page shows the notice when the server names a newer version, and not otherwise", async () => {
  window.history.replaceState(null, "", "/account");
  const session = { state: "signed-in", name: "Ada", version: "3.0.0-preview.1", role: "admin" };
  vi.stubGlobal(
    "fetch",
    vi.fn(async (path: string) =>
      path === "/api/v1/session"
        ? new Response(JSON.stringify({ ...session, update }), { status: 200 })
        : new Response(JSON.stringify({}), { status: 200 }),
    ),
  );
  const first = render(<App />);
  expect(await screen.findByText(/IBRAMENU 3.0.0-preview.2 is available/)).toBeTruthy();
  first.unmount();

  vi.stubGlobal(
    "fetch",
    vi.fn(async (path: string) =>
      path === "/api/v1/session"
        ? new Response(JSON.stringify(session), { status: 200 })
        : new Response(JSON.stringify({}), { status: 200 }),
    ),
  );
  render(<App />);
  await screen.findByRole("button", { name: "Sign out" });
  expect(screen.queryByText(/is available/)).toBeNull();
});
