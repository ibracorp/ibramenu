import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import type { Guest, UsageHistory } from "./api";
import { HostUsage, ProxmoxUsage, timeMarks } from "./Usage";

afterEach(() => {
  cleanup();
  window.localStorage.clear();
  vi.unstubAllGlobals();
});

/** Lets the server give these answers, in this order. */
function serverAnswers(...answers: [code: number, body: object][]) {
  const fetch = vi.fn(async (_path: string, _options?: RequestInit) => {
    const next = answers.shift();
    if (!next) throw new TypeError("no connection");
    return new Response(JSON.stringify(next[1]), { status: next[0] });
  });
  vi.stubGlobal("fetch", fetch);
  return fetch;
}

const to = 1798545600;
const day = (series: UsageHistory["series"]): UsageHistory => ({ from: to - 86400, to, step: 300, series });
const guests = [
  { id: 101, name: "web", status: "running", template: false },
  { id: 102, name: "old", status: "stopped", template: false },
  { id: 9000, name: "debian", status: "stopped", template: true },
] as Guest[];

const nodes = day([
  {
    kind: "node",
    ref: "pve",
    name: "pve",
    // Nothing was recorded between the second and the third point.
    points: [
      [to - 4500, 0.1, 0.5, null],
      [to - 4200, 0.2, 0.5, null],
      [to - 300, 0.9, 0.52, null],
    ],
  },
]);

test("the graphs of a Proxmox server open on request and stay open the next time", async () => {
  const fetch = serverAnswers([200, nodes], [200, { ...nodes, from: to - 7 * 86400, step: 1800 }], [200, day([])], [200, nodes]);
  const { unmount } = render(<ProxmoxUsage id={3} guests={guests} />);
  expect(fetch).not.toHaveBeenCalled();
  fireEvent.click(screen.getByRole("button", { name: "Show graphs" }));

  const cpu = await screen.findByRole("img", { name: /^CPU of pve over the last 24 hours: latest 90%, average 40%, peak 90%/ });
  expect(fetch.mock.calls[0]?.[0]).toBe("/api/v1/proxmox/3/usage?hours=24&show=nodes");
  expect(screen.getByRole("img", { name: /^Memory of pve/ })).toBeTruthy();
  expect(screen.queryByRole("img", { name: /^Disk/ })).toBeNull();
  // Two stretches: the gap is not drawn as a line.
  expect(cpu.querySelectorAll("path.line, circle.lone").length).toBe(2);

  // The arrow keys read one moment after another.
  fireEvent.keyDown(cpu, { key: "ArrowLeft" });
  expect(cpu.closest("figure")?.querySelector(".reading")?.textContent).toMatch(/ 20%$/);

  fireEvent.click(screen.getByRole("button", { name: "7 days" }));
  await screen.findByText(/each point is a half-hour average/);
  expect(fetch.mock.calls[1]?.[0]).toBe("/api/v1/proxmox/3/usage?hours=168&show=nodes");

  // A template has no usage, so it isn't offered.
  expect(screen.queryByRole("option", { name: "debian (9000)" })).toBeNull();
  fireEvent.change(screen.getByLabelText("Show the usage of"), { target: { value: "102" } });
  expect(await screen.findByText(/Nothing was recorded in the last 7 days.*A guest is only recorded while it's running\./)).toBeTruthy();
  expect(fetch.mock.calls[2]?.[0]).toBe("/api/v1/proxmox/3/usage?hours=168&show=guest&guest=102");
  expect(screen.getByText("old isn't running, so nothing is being recorded for it now.")).toBeTruthy();

  unmount();
  render(<ProxmoxUsage id={3} guests={guests} />);
  expect(await screen.findByRole("img", { name: /^CPU of pve/ })).toBeTruthy();
  fireEvent.click(screen.getByRole("button", { name: "Close" }));
  expect(screen.getByRole("button", { name: "Show graphs" })).toBeTruthy();
});

test("a Linux server shows load, memory and disk, and a load above all its CPUs", async () => {
  const fetch = serverAnswers([
    200,
    day([{ kind: "linux", ref: "", name: "media", points: [[to - 600, 0.5, 0.25, 0.4], [to - 300, 2.5, 0.25, 0.4]] }]),
  ]);
  render(<HostUsage id={7} name="media" onClose={() => {}} />);
  const load = await screen.findByRole("img", { name: /^Load per CPU of media over the last 24 hours: latest 2\.50, average 1\.50, peak 2\.50/ });
  expect(fetch.mock.calls[0]?.[0]).toBe("/api/v1/hosts/7/usage?hours=24");
  // The graph grows past 1 instead of cutting the line off.
  expect([...load.querySelectorAll("text.scale")].map((text) => text.textContent).slice(0, 3)).toEqual(["0", "1.5", "3"]);
  expect(screen.getByRole("img", { name: /^Memory of media.*latest 25%/ })).toBeTruthy();
  expect(screen.getByRole("img", { name: /^Disk of media.*latest 40%/ })).toBeTruthy();
});

test("says why the graphs couldn't be read", async () => {
  serverAnswers([500, { error: "Something went wrong on the server." }]);
  render(<HostUsage id={7} name="media" onClose={() => {}} />);
  expect((await screen.findByRole("alert")).textContent).toBe("Something went wrong on the server.");
});

test("marks the hours of a day and the days of a week", () => {
  const noon = new Date(2026, 11, 29, 12, 30).getTime() / 1000;
  expect(timeMarks(noon - 86400, noon).map((mark) => new Date(mark.at * 1000).getHours())).toEqual([18, 0, 6, 12]);
  const week = timeMarks(noon - 7 * 86400, noon);
  expect(week.length).toBe(7);
  expect(week.every((mark) => new Date(mark.at * 1000).getHours() === 0)).toBe(true);
});
