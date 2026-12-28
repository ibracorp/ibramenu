import { cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import type { ScheduleRun } from "./api";
import { writePdf } from "./pdf";
import { ReportPanel, reportCsv, reportLines, reportText } from "./ReportPanel";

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
    "With notes1",
    "OK1",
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
  expect(rows).toEqual(["vault Linux server2 issues", '=pve, "home" Proxmox1 issue', "media Linux server1 note", "alpha Linux serverOK"]);
  expect(screen.queryByText("No update is waiting.")).toBeNull();

  fireEvent.click(screen.getByRole("button", { name: /^alpha/ }));
  expect(screen.getByText("No update is waiting.").closest("li")?.className).toBe("good");
  expect(screen.queryByText("A newer image is offered for nginx:1.27.")).toBeNull();
  press("Expand all");
  expect(screen.getByText("A newer image is offered for nginx:1.27.")).toBeTruthy();
  press("Collapse all");
  expect(screen.queryByText("No update is waiting.")).toBeNull();
});

test("groups the findings by check", async () => {
  show();
  await screen.findByText("Servers checked");
  press("By check");
  expect(screen.getAllByRole("heading", { level: 3 }).map((heading) => heading.textContent)).toEqual(["Health", "Updates", "Docker", "Proxmox"]);
  const health = screen.getByRole("heading", { name: "Health" }).parentElement!;
  expect(items(health)).toEqual(["Needs attention: vault: Its disk is 95% full, with 5.0 GB free."]);
  expect(within(health).getByText("OK on 2 servers: media, alpha.")).toBeTruthy();
});

test("finds a server or a word", async () => {
  show();
  await screen.findByText("Servers checked");
  press("By server (4)");
  fireEvent.change(screen.getByLabelText("Search this report"), { target: { value: "IMAGE" } });
  expect(Array.from(document.querySelectorAll("ul.servers > li strong")).map((name) => name.textContent)).toEqual(["media"]);
  fireEvent.change(screen.getByLabelText("Search this report"), { target: { value: "nothing like it" } });
  expect(screen.getByText("Nothing in this report matches “nothing like it”.")).toBeTruthy();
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
  // One button opens the choices, and choosing one closes them again.
  expect(screen.queryByRole("menu")).toBeNull();
  for (const choice of ["Spreadsheet (CSV)", "Text (Markdown)", "PDF"]) {
    press("Export");
    expect(within(screen.getByRole("menu")).getAllByRole("menuitem").map((item) => item.textContent)).toEqual([
      "Spreadsheet (CSV)",
      "Text (Markdown)",
      "PDF",
    ]);
    fireEvent.click(screen.getByRole("menuitem", { name: choice }));
    expect(screen.queryByRole("menu")).toBeNull();
  }
  click.mockRestore();
  expect(names.map((name) => name.replace(/\d{4}-\d{2}-\d{2}/, "DAY"))).toEqual([
    "nightly-check-DAY.csv",
    "nightly-check-DAY.md",
    "nightly-check-DAY.pdf",
  ]);
  expect(made.map((blob) => blob.type)).toEqual(["text/csv;charset=utf-8", "text/markdown;charset=utf-8", "application/pdf"]);
  // Escape closes the list without saving anything.
  press("Export");
  fireEvent.keyDown(document, { key: "Escape" });
  expect(screen.queryByRole("menu")).toBeNull();
  expect(made).toHaveLength(3);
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
  expect(text).toContain("### alpha (Linux server)\n\n- OK: No service has failed.\n- OK: No update is waiting.\n");
});

test("writes the report as a PDF with the problems first", () => {
  const lines = reportLines(run, "3 things need attention.");
  const texts = lines.map((line) => line.text);
  expect(texts.slice(0, 2)).toEqual(["Nightly check", expect.any(String)]);
  expect(texts).toContain("Servers checked: 4    Need attention: 2    With notes: 1    OK: 1");
  expect(texts.indexOf("Needs attention")).toBeLessThan(texts.indexOf("Server by server"));
  expect(texts).toContain("• Its disk is 95% full, with 5.0 GB free.");

  const file = new TextDecoder("latin1").decode(writePdf("Nightly check", lines, "IBRAMENU report"));
  expect(file.startsWith("%PDF-1.4")).toBe(true);
  expect(file.trimEnd().endsWith("%%EOF")).toBe(true);
  expect(file).toContain("(Nightly check) Tj");
  // Brackets in a finding are escaped, or the file would break.
  expect(file).toContain("No backup job covers guest 104 \\(db\\).");
  expect(file).toContain("Page 1 of 1");
  // The table at the end points at the start of every object.
  const table = Number(/startxref\n(\d+)/.exec(file)![1]);
  expect(file.slice(table, table + 4)).toBe("xref");
  const places = [...file.slice(table).matchAll(/^(\d{10}) 00000 n /gm)].map((found) => Number(found[1]));
  places.forEach((place, index) => expect(file.slice(place, place + 8)).toBe(`${index + 1} 0 obj\n`.slice(0, 8)));
});

test("a PDF wraps long lines and starts new pages", () => {
  const long = Array.from({ length: 120 }, (_, index) => ({ text: `Line ${index} ${"word ".repeat(40)}` }));
  const file = new TextDecoder("latin1").decode(writePdf("Long", long, "IBRAMENU report"));
  const pages = Number(/\/Count (\d+)/.exec(file)![1]);
  expect(pages).toBeGreaterThan(3);
  expect(file).toContain(`Page ${pages} of ${pages}`);
  // A sign the standard fonts cannot write becomes a question mark instead of breaking the file.
  expect(new TextDecoder("latin1").decode(writePdf("x", [{ text: "服务器 café" }], "f"))).toContain("(??? caf\xe9) Tj");
});
