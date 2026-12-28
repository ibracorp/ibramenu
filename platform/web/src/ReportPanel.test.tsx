import { cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import type { ScheduleRun } from "./api";
import { ReportPanel, reportCsv, reportText } from "./ReportPanel";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

const run: ScheduleRun = {
  id: 3,
  scheduleId: 7,
  scheduleName: "Nightly check",
  kind: "check",
  startedBy: "schedule",
  dueAt: 1_800_000_000,
  startedAt: 1_800_000_000,
  finishedAt: 1_800_000_060,
  state: "attention",
  attention: 3,
  report: {
    systems: [
      {
        kind: "linux",
        name: "alpha",
        findings: [
          { level: "ok", check: "health", text: "No service has failed." },
          { level: "ok", check: "updates", text: "No update is waiting." },
        ],
      },
      {
        kind: "linux",
        name: "media",
        findings: [
          { level: "ok", check: "health", text: "No service has failed." },
          { level: "info", check: "docker", text: "A newer image is offered for nginx:1.27." },
        ],
      },
      {
        kind: "linux",
        name: "vault",
        findings: [
          { level: "attention", check: "health", text: "Its disk is 95% full, with 5.0 GB free." },
          { level: "ok", check: "health", text: "No service has failed." },
          { level: "attention", check: "updates", text: "2 updates are waiting, 1 of them a security update." },
        ],
      },
      {
        kind: "proxmox",
        name: "=pve, \"home\"",
        findings: [{ level: "attention", check: "proxmox", text: "No backup job covers guest 104 (db)." }],
      },
    ],
  },
};

function show() {
  vi.stubGlobal(
    "fetch",
    vi.fn(async () => new Response(JSON.stringify(run), { status: 200 })),
  );
  const onClose = vi.fn();
  render(<ReportPanel run={run} result={() => "3 things need attention."} resultClass={() => "bad"} onClose={onClose} />);
  return onClose;
}

const items = (list: HTMLElement) =>
  within(list)
    .getAllByRole("listitem")
    .map((item) => item.textContent);
const press = (name: string) => fireEvent.click(screen.getByRole("button", { name }));

test("sums up a report and starts with what needs attention", async () => {
  show();
  await screen.findByText("Servers checked");
  expect(Array.from(document.querySelectorAll(".tiles div")).map((tile) => tile.textContent)).toEqual([
    "Servers checked4",
    "Need attention2",
    "With something to note1",
    "Fine1",
  ]);
  expect(screen.getByRole("button", { name: "Needs attention (2)" }).getAttribute("aria-pressed")).toBe("true");
  // Only the servers with a problem, the one with the most first, and only their problems.
  const servers = Array.from(document.querySelectorAll("ul.servers > li")).map((item) => item.querySelector("strong")?.textContent);
  expect(servers).toEqual(["vault", '=pve, "home"']);
  expect(screen.queryByText("No service has failed.")).toBeNull();
});

test("lists every server closed, and opens one or all", async () => {
  show();
  await screen.findByText("Servers checked");
  press("By server (4)");
  const rows = Array.from(document.querySelectorAll("ul.servers > li > button")).map((row) => row.textContent);
  expect(rows).toEqual(["vault Linux server2 to look at", '=pve, "home" Proxmox1 to look at', "media Linux server1 note", "alpha Linux serverFine"]);
  expect(screen.queryByText("No update is waiting.")).toBeNull();

  fireEvent.click(screen.getByRole("button", { name: /^alpha/ }));
  expect(screen.getByText("No update is waiting.").closest("li")?.className).toBe("good");
  expect(screen.queryByText("A newer image is offered for nginx:1.27.")).toBeNull();
  press("Open all");
  expect(screen.getByText("A newer image is offered for nginx:1.27.")).toBeTruthy();
  press("Close all");
  expect(screen.queryByText("No update is waiting.")).toBeNull();
});

test("groups the findings by check", async () => {
  show();
  await screen.findByText("Servers checked");
  press("By check");
  expect(screen.getAllByRole("heading", { level: 3 }).map((heading) => heading.textContent)).toEqual(["Health", "Updates", "Docker", "Proxmox"]);
  const health = screen.getByRole("heading", { name: "Health" }).parentElement!;
  expect(items(health)).toEqual(["Needs attention: vault: Its disk is 95% full, with 5.0 GB free."]);
  expect(within(health).getByText("Fine on 2 servers: media, alpha.")).toBeTruthy();
});

test("finds a server or a word", async () => {
  show();
  await screen.findByText("Servers checked");
  press("By server (4)");
  fireEvent.change(screen.getByLabelText("Find in this report"), { target: { value: "IMAGE" } });
  expect(Array.from(document.querySelectorAll("ul.servers > li strong")).map((name) => name.textContent)).toEqual(["media"]);
  fireEvent.change(screen.getByLabelText("Find in this report"), { target: { value: "nothing like it" } });
  expect(screen.getByText("Nothing in this report holds “nothing like it”.")).toBeTruthy();
});

test("saves the report as a file without asking the server", async () => {
  show();
  await screen.findByText("Servers checked");
  const made: Blob[] = [];
  vi.stubGlobal("URL", { createObjectURL: (blob: Blob) => (made.push(blob), "blob:report"), revokeObjectURL: vi.fn() });
  const names: string[] = [];
  const click = vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(function (this: HTMLAnchorElement) {
    names.push(this.download);
  });
  press("Save as spreadsheet");
  press("Save as text");
  click.mockRestore();
  expect(names.map((name) => name.replace(/\d{4}-\d{2}-\d{2}/, "DAY"))).toEqual(["nightly-check-DAY.csv", "nightly-check-DAY.md"]);
  expect(made.map((blob) => blob.type)).toEqual(["text/csv;charset=utf-8", "text/markdown;charset=utf-8"]);
  expect(fetch).toHaveBeenCalledTimes(1);
});

test("writes a spreadsheet that cannot be read as formulas", () => {
  const lines = reportCsv(run).split("\r\n");
  expect(lines[0]).toBe('"Server","Kind","Result","Check","Finding"');
  expect(lines[1]).toBe('"vault","Linux server","Needs attention","Health","Its disk is 95% full, with 5.0 GB free."');
  // A name that begins like a formula is kept as text, and quotes are doubled.
  expect(lines[4]).toBe('"\'=pve, ""home""","Proxmox","Needs attention","Proxmox","No backup job covers guest 104 (db)."');
  expect(lines).toHaveLength(10);
});

test("writes the report as text, problems first", () => {
  const text = reportText(run, "3 things need attention.");
  expect(text).toContain("3 things need attention.\n\n## Needs attention\n\n- vault: Its disk is 95% full, with 5.0 GB free.\n");
  expect(text).toContain("### alpha (Linux server)\n\n- Fine: No service has failed.\n- Fine: No update is waiting.\n");
});
