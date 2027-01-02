import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import type { Job } from "./api";
import { RoleContext, type Role } from "./Role";
import { StopJob } from "./StopJob";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

const job = (more: Partial<Job>): Job => ({
  id: 4, user: "Ada", action: "backup", subject: "backups", guestId: 101, guestName: "media", state: "running", startedAt: 1, ...more,
});
const show = (one: Job, role: Role = "admin", onAsked = vi.fn()) =>
  render(
    <RoleContext.Provider value={role}>
      <StopJob id={1} job={one} onAsked={onAsked} />
    </RoleContext.Provider>,
  );

test("stops a running backup only after a question", async () => {
  const asked = { ...job({}), detail: "Stop requested by Ada." };
  const fetch = vi.fn(async () => new Response(JSON.stringify(asked), { status: 202 }));
  vi.stubGlobal("fetch", fetch);
  const onAsked = vi.fn();
  show(job({}), "operator", onAsked);
  fireEvent.click(screen.getByRole("button", { name: "Stop this backup" }));
  expect(screen.getByText(/Proxmox removes the unfinished backup file/)).toBeTruthy();
  expect(fetch).not.toHaveBeenCalled();
  fireEvent.click(screen.getByRole("button", { name: "Keep going" }));
  expect(fetch).not.toHaveBeenCalled();
  fireEvent.click(screen.getByRole("button", { name: "Stop this backup" }));
  fireEvent.click(screen.getByRole("button", { name: "Yes, stop it" }));
  await vi.waitFor(() => expect(onAsked).toHaveBeenCalledWith(asked));
  const [path, options] = fetch.mock.calls[0] as unknown as [string, RequestInit];
  expect(path).toBe("/api/v1/proxmox/1/jobs/4/stop");
  expect(options.method).toBe("POST");
});

test("says what the server answered when it can't stop", async () => {
  vi.stubGlobal("fetch", vi.fn(async () => new Response(JSON.stringify({ error: "This has already ended, so there's nothing to stop." }), { status: 409 })));
  show(job({ action: "restore", subject: "300" }));
  fireEvent.click(screen.getByRole("button", { name: "Stop this restore" }));
  expect(screen.getByText(/Proxmox removes the half-restored guest/)).toBeTruthy();
  fireEvent.click(screen.getByRole("button", { name: "Yes, stop it" }));
  expect((await screen.findByRole("alert")).textContent).toBe("This has already ended, so there's nothing to stop.");
});

test("offers Stop only for what can be stopped, and only to who may start it", () => {
  const nothing = (one: Job, role: Role) => {
    const { container } = show(one, role);
    expect(container.textContent).toBe("");
    cleanup();
  };
  nothing(job({}), "viewer");
  nothing(job({ action: "restore" }), "operator");
  nothing(job({ action: "download-template" }), "operator");
  nothing(job({ action: "snapshot" }), "admin");
  nothing(job({ state: "ok" }), "admin");
  nothing(job({ state: "stopped" }), "admin");
  // Once asked, there is nothing to press: Proxmox is ending the task.
  const { container } = show(job({ detail: "Stop requested by Ada." }));
  expect(container.textContent).toBe(" Stopping…");
  expect(screen.queryByRole("button")).toBeNull();
});
