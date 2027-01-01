import { act, cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { App } from "./App";
import { HelpPage } from "./HelpPage";
import { RoleContext } from "./Role";

afterEach(() => {
  cleanup();
  window.history.replaceState(null, "", "/");
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

const report = { made: 1798500000, ibramenu: { version: "3.0.0-preview.2" }, linuxServers: [{ server: 1, os: "debian" }] };

function serverWith(answer: [number, object]) {
  const fetch = vi.fn(async () => new Response(JSON.stringify(answer[1]), { status: answer[0] }));
  vi.stubGlobal("fetch", fetch);
  return fetch;
}

test("the file is shown before it can be saved, and what is saved is what is shown", async () => {
  const fetch = serverWith([200, report]);
  const saved: Blob[] = [];
  URL.createObjectURL = vi.fn((file: Blob) => (saved.push(file), "blob:file"));
  URL.revokeObjectURL = vi.fn();
  const clicked = vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(() => {});
  render(<HelpPage version="3.0.0-preview.2" />);

  // Nothing is asked for, and nothing can be saved, until the person wants to see it.
  expect(fetch).not.toHaveBeenCalled();
  expect(screen.queryByRole("button", { name: "Download" })).toBeNull();
  fireEvent.click(screen.getByRole("button", { name: "Show the file" }));
  const shown = await screen.findByLabelText("The diagnostics file");
  expect(fetch).toHaveBeenCalledWith("/api/v1/diagnostics", expect.objectContaining({ method: "GET" }));
  expect(shown.textContent).toBe(JSON.stringify(report, null, 2));

  await act(async () => {});
  fireEvent.click(screen.getByRole("button", { name: "Download" }));
  expect(clicked).toHaveBeenCalledOnce();
  expect(await saved[0]!.text()).toBe(shown.textContent + "\n");
});

test("the links for feedback go to the right forms", () => {
  serverWith([200, report]);
  render(<HelpPage />);
  const to = (name: string) => screen.getByRole("link", { name }).getAttribute("href");
  expect(to("Report a problem")).toBe("https://github.com/ibracorp/ibramenu/issues/new?template=1-bug-version-3.yml");
  expect(to("Suggest an idea")).toBe("https://github.com/ibracorp/ibramenu/issues/new?template=3-idea.yml");
  expect(to("Request an app")).toBe("https://github.com/ibracorp/ibramenu/issues/new?template=4-app-request.yml");
  expect(to("Ask on Discord")).toBe("https://discord.gg/VWAG7rZ");
  expect(to("When something goes wrong")).toContain("/platform/docs/troubleshooting.md#when-something-goes-wrong");
});

test("a problem with the file is said in words", async () => {
  serverWith([500, { error: "Something went wrong. The server's log has the details." }]);
  render(<HelpPage />);
  fireEvent.click(screen.getByRole("button", { name: "Show the file" }));
  expect((await screen.findByRole("alert")).textContent).toBe("Something went wrong. The server's log has the details.");
  expect(screen.getByRole("button", { name: "Show the file" })).toBeTruthy();
});

test("only an administrator is offered the file", () => {
  const fetch = serverWith([200, report]);
  render(
    <RoleContext value="operator">
      <HelpPage />
    </RoleContext>,
  );
  expect(screen.getByText("The diagnostics file is for administrators.")).toBeTruthy();
  expect(screen.queryByRole("button", { name: "Show the file" })).toBeNull();
  expect(screen.getByRole("link", { name: "Report a problem" })).toBeTruthy();
  expect(fetch).not.toHaveBeenCalled();
});

test("the foot of every page leads to Help", async () => {
  serverWith([200, { state: "signed-in", name: "Ada", version: "1.2.3", role: "viewer" }]);
  window.history.replaceState(null, "", "/account");
  render(<App />);
  await act(async () => {});
  fireEvent.click(await screen.findByRole("link", { name: "Help and feedback" }));
  expect(await screen.findByRole("heading", { level: 1, name: "Help" })).toBeTruthy();
  expect(window.location.pathname).toBe("/help");
  expect(document.title).toBe("Help · IBRAMENU");
});
