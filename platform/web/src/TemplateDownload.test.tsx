import { act, cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { TemplateDownload } from "./TemplateDownload";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

const one = (section: string, template: string, headline: string) => ({ template, os: "", version: "", section, headline });
const catalogue = {
  canDownload: true,
  command: "pveum role modify IbramenuCreate --append 1 --privs Datastore.AllocateTemplate",
  storage: ["local"],
  templates: [
    one("system", "alpine-3.22-default_20250617_amd64.tar.xz", "LXC default image for alpine 3.22"),
    one("system", "debian-13-standard_13.1-2_amd64.tar.zst", "Debian 13 Trixie (standard)"),
    one("turnkeylinux", "debian-12-turnkey-nextcloud_18.1-1_amd64.tar.gz", "TurnKey Nextcloud"),
  ],
};
const job = {
  id: 9, user: "Ada", action: "download-template", subject: "alpine-3.22-default_20250617_amd64.tar.xz to local on pve1",
  guestId: 0, guestName: "", guestKind: "", state: "running", startedAt: 1, finishedAt: 0,
};

/** Answers each request by its method and path. A list is used up one answer at a time, and its last answer stays. */
function serve(answers: Record<string, [number, object][]>) {
  const fetch = vi.fn(async (path: string, options?: RequestInit) => {
    const list = answers[`${options?.method ?? "GET"} ${path.replace("/api/v1", "")}`];
    if (!list?.length) throw new TypeError(`no answer for ${path}`);
    const next = list.length > 1 ? list.shift()! : list[0]!;
    return new Response(JSON.stringify(next[1]), { status: next[0] });
  });
  vi.stubGlobal("fetch", fetch);
  return fetch;
}

const have = ["debian-13-standard_13.1-2_amd64.tar.zst"];

test("downloads a template and hands its volume back", async () => {
  const fetch = serve({
    "GET /proxmox/1/nodes/pve1/templates": [[200, catalogue]],
    "POST /proxmox/1/nodes/pve1/templates": [[202, job]],
    "GET /proxmox/1/jobs": [[200, { jobs: [{ ...job, state: "ok", finishedAt: 2 }] }]],
  });
  const done = vi.fn();
  render(<TemplateDownload id={1} node="pve1" have={have} onDone={done} />);
  const choice = (await screen.findByLabelText("Template to download")) as HTMLSelectElement;
  // Grouped as Proxmox groups them, without the ending of the file, and what is there already can't be chosen again.
  expect(Array.from(choice.querySelectorAll("optgroup")).map((group) => group.label)).toEqual(["Operating systems", "TurnKey Linux apps"]);
  expect(Array.from(choice.options).map((option) => `${option.textContent}${option.disabled ? " -" : ""}`)).toEqual([
    "Choose one of 3",
    "alpine-3.22-default_20250617",
    "debian-13-standard_13.1-2 (downloaded) -",
    "debian-12-turnkey-nextcloud_18.1-1",
  ]);
  // One storage needs no choice: the button names it.
  expect(screen.queryByLabelText("Save it on")).toBeNull();

  fireEvent.click(screen.getByRole("button", { name: "Download to local" }));
  expect(await screen.findByText("Choose a template to download.")).toBeTruthy();
  fireEvent.change(choice, { target: { value: "alpine-3.22-default_20250617_amd64.tar.xz" } });
  expect(screen.getByText("LXC default image for alpine 3.22")).toBeTruthy();
  fireEvent.click(screen.getByRole("button", { name: "Download to local" }));
  expect(await screen.findByText("Downloading to local on pve1…")).toBeTruthy();
  const sent = fetch.mock.calls.find(([, options]) => options?.method === "POST")!;
  expect(sent[0]).toBe("/api/v1/proxmox/1/nodes/pve1/templates");
  expect(JSON.parse(String(sent[1]?.body))).toEqual({ storage: "local", template: "alpine-3.22-default_20250617_amd64.tar.xz" });

  expect(await screen.findByText(/^Downloaded\./, {}, { timeout: 4000 })).toBeTruthy();
  expect(done).toHaveBeenCalledWith("local:vztmpl/alpine-3.22-default_20250617_amd64.tar.xz");
});

test("says why a download failed", async () => {
  serve({
    "GET /proxmox/1/nodes/pve1/templates": [[200, { ...catalogue, storage: ["local", "nas"] }]],
    "POST /proxmox/1/nodes/pve1/templates": [[202, job]],
    "GET /proxmox/1/jobs": [[200, { jobs: [{ ...job, state: "failed", detail: "download failed: 500 Can't connect", finishedAt: 2 }] }]],
  });
  const done = vi.fn();
  render(<TemplateDownload id={1} node="pve1" have={[]} onDone={done} />);
  fireEvent.change(await screen.findByLabelText("Template to download"), { target: { value: "alpine-3.22-default_20250617_amd64.tar.xz" } });
  // With two storages, the person chooses.
  fireEvent.change(screen.getByLabelText("Save it on"), { target: { value: "nas" } });
  fireEvent.click(screen.getByRole("button", { name: "Download" }));
  expect((await screen.findByRole("alert", {}, { timeout: 4000 })).textContent).toBe("The download failed: download failed: 500 Can't connect");
  expect(done).not.toHaveBeenCalled();
  // It can be tried again.
  expect(screen.getByRole("button", { name: "Download" })).toBeTruthy();
});

test("shows the command when the create token can't download, and checks again", async () => {
  serve({
    "GET /proxmox/1/nodes/pve1/templates": [[200, { ...catalogue, canDownload: false }], [200, catalogue]],
  });
  render(<TemplateDownload id={1} node="pve1" have={[]} onDone={() => {}} />);
  expect(await screen.findByText("Downloading needs one more privilege.")).toBeTruthy();
  expect(screen.getByText(catalogue.command)).toBeTruthy();
  expect(screen.queryByLabelText("Template to download")).toBeNull();
  expect(screen.getByText(/add and remove container templates and ISO images/)).toBeTruthy();
  await act(async () => {});
  fireEvent.click(screen.getByRole("button", { name: "Check again" }));
  expect(await screen.findByLabelText("Template to download")).toBeTruthy();
});

test("says so when the list can't be read or no storage takes templates", async () => {
  serve({ "GET /proxmox/1/nodes/pve1/templates": [[422, { error: "This node isn't online, so nothing can be downloaded to it right now." }]] });
  render(<TemplateDownload id={1} node="pve1" have={[]} onDone={() => {}} />);
  expect((await screen.findByRole("alert")).textContent).toBe("This node isn't online, so nothing can be downloaded to it right now.");
  cleanup();
  serve({ "GET /proxmox/1/nodes/pve1/templates": [[200, { ...catalogue, storage: [] }]] });
  render(<TemplateDownload id={1} node="pve1" have={[]} onDone={() => {}} />);
  expect(await screen.findByText(/No storage on node pve1 allows container templates/)).toBeTruthy();
});
