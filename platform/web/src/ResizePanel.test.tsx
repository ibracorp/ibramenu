import { act, cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { ResizePanel } from "./ResizePanel";
import type { Guest } from "./api";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

const gib = 1024 ** 3;
const vm: Guest = {
  id: 100, name: "docker", kind: "vm", node: "pve1", status: "running", template: false, cpu: 0.1, cpus: 4, memory: gib, maxMemory: 8 * gib,
  uptime: 3600, noBackup: false,
};
const container: Guest = { ...vm, id: 201, name: "pihole", kind: "container" };
const size = {
  kind: "vm", running: true, cores: 4, memoryMb: 8192, disk: "scsi0", diskStorage: "local-lvm", diskGb: 64, sockets: 1, maxCores: 8,
  maxMemoryMb: 32768, confirm: "docker",
};
const job = { id: 5, user: "Ada", action: "resize", subject: "", guestId: 100, guestName: "docker", guestKind: "vm", state: "ok", startedAt: 1, finishedAt: 1 };

/** Answers each request by its method and path, and keeps what was sent. */
function serve(answers: Record<string, [number, object][]>) {
  const sent: object[] = [];
  vi.stubGlobal("fetch", vi.fn(async (path: string, options?: RequestInit) => {
    const list = answers[`${options?.method ?? "GET"} ${path.replace("/api/v1", "")}`];
    if (!list?.length) throw new TypeError(`no answer for ${path}`);
    if (options?.body) sent.push(JSON.parse(String(options.body)));
    const next = list.length > 1 ? list.shift()! : list[0]!;
    return new Response(JSON.stringify(next[1]), { status: next[0] });
  }));
  return sent;
}

const type = (label: string, value: string) => fireEvent.change(screen.getByLabelText(label), { target: { value } });
const press = async (name: string) => {
  await act(async () => {});
  fireEvent.click(screen.getByRole("button", { name }));
};

test("changes processor and memory of a running VM, and says when they take effect", async () => {
  const sent = serve({
    "GET /proxmox/1/guests/100/size": [[200, size], [200, { ...size, pendingCores: 6 }]],
    "POST /proxmox/1/guests/100/size": [[202, { ...job, subject: "to 6 CPU cores" }]],
  });
  const onSent = vi.fn();
  render(<ResizePanel id={1} guest={vm} busy={false} onSent={onSent} onClose={() => {}} />);
  // The form starts with what the guest has now.
  expect(((await screen.findByLabelText("CPU cores")) as HTMLInputElement).value).toBe("4");
  expect((screen.getByLabelText("Memory (MB)") as HTMLInputElement).value).toBe("8192");
  expect((screen.getByLabelText("Disk (GB)") as HTMLInputElement).value).toBe("64");
  expect(screen.getByText("scsi0 on local-lvm. A disk can only grow.")).toBeTruthy();
  expect(screen.getByText(/take effect when it's next restarted from here or from Proxmox/)).toBeTruthy();
  // No name or password while the disk stays as it is.
  expect(screen.queryByLabelText("Your password")).toBeNull();

  // Nothing changed is not sent.
  await press("Resize");
  expect((await screen.findByRole("alert")).textContent).toBe("Nothing to change: these are the sizes it has now.");

  type("CPU cores", "6");
  await press("Resize");
  expect(await screen.findByText("Saved. It takes effect when the VM is next restarted.")).toBeTruthy();
  // Only what differs is sent.
  expect(sent).toEqual([{ cores: 6 }]);
  expect(onSent).toHaveBeenCalledTimes(1);
  // What Proxmox holds back until the restart is shown.
  expect(await screen.findByText("After the next restart: 6 CPU cores")).toBeTruthy();
});

test("growing a disk warns that it can't be undone, and asks for the name and the password", async () => {
  const sent = serve({
    "GET /proxmox/1/guests/100/size": [[200, size]],
    "POST /proxmox/1/guests/100/size": [[403, { error: "Incorrect password." }], [202, { ...job, state: "running", finishedAt: 0 }]],
  });
  const onSent = vi.fn();
  render(<ResizePanel id={1} guest={vm} busy={false} onSent={onSent} onClose={() => {}} />);
  await screen.findByLabelText("Disk (GB)");

  // The field itself refuses a smaller disk.
  expect((screen.getByLabelText("Disk (GB)") as HTMLInputElement).min).toBe("64");
  type("Disk (GB)", "32");
  expect(screen.queryByText("Growing a disk can't be undone.")).toBeNull();

  type("Disk (GB)", "100");
  expect(screen.getByText("Growing a disk can't be undone.")).toBeTruthy();
  expect(screen.getByText(/the partition and file system inside the VM have to grow too/)).toBeTruthy();
  expect(screen.getByText("Type docker to confirm.")).toBeTruthy();
  type("Name of the VM", "docker");
  type("Your password", "wrong");
  await press("Resize");
  expect((await screen.findByRole("alert")).textContent).toBe("Incorrect password.");
  expect(onSent).not.toHaveBeenCalled();

  type("Your password", "correct horse battery");
  await press("Resize");
  await vi.waitFor(() => expect(onSent).toHaveBeenCalledTimes(1));
  expect(sent.at(-1)).toEqual({ diskGb: 100, confirm: "docker", password: "correct horse battery" });
});

test("a container changes straight away, and a VM with two sockets keeps its processor", async () => {
  serve({
    "GET /proxmox/1/guests/201/size": [[200, { ...size, kind: "container", disk: "rootfs", diskGb: 8, cores: 1, memoryMb: 512, confirm: "pihole" }]],
    "GET /proxmox/1/guests/100/size": [[200, { ...size, sockets: 2, running: false, disk: "", diskGb: 0, diskStorage: "" }]],
  });
  render(<ResizePanel id={1} guest={container} busy={false} onSent={() => {}} onClose={() => {}} />);
  expect(await screen.findByText("A container gets its new processor and memory straight away, without a restart.")).toBeTruthy();
  type("Disk (GB)", "16");
  expect(screen.getByText(/the container's file system with it/)).toBeTruthy();
  expect(screen.getByLabelText("Name of the container")).toBeTruthy();
  cleanup();

  render(<ResizePanel id={1} guest={vm} busy={false} onSent={() => {}} onClose={() => {}} />);
  expect(((await screen.findByLabelText("CPU cores")) as HTMLInputElement).disabled).toBe(true);
  expect(screen.getByText("This VM has 2 sockets. Change its processor in Proxmox.")).toBeTruthy();
  expect(screen.getByText(/This VM is stopped, so it starts with the new processor and memory\. IBRAMENU couldn't tell which disk/)).toBeTruthy();
  expect(screen.queryByLabelText("Disk (GB)")).toBeNull();
});

test("says so while the disk grows or when the size can't be read", async () => {
  serve({ "GET /proxmox/1/guests/100/size": [[422, { error: "This guest's node isn't responding, so nothing can be done with it right now." }]] });
  render(<ResizePanel id={1} guest={vm} busy={false} onSent={() => {}} onClose={() => {}} />);
  expect(await screen.findByText("This guest's node isn't responding, so nothing can be done with it right now.")).toBeTruthy();
  expect(screen.queryByRole("button", { name: "Resize" })).toBeNull();
});

test("says what the guest has once a growing disk is done", async () => {
  const small = { ...size, kind: "container", disk: "rootfs", diskGb: 8, cores: 1, memoryMb: 512, confirm: "pihole" };
  serve({
    "GET /proxmox/1/guests/201/size": [[200, small], [200, { ...small, cores: 2, memoryMb: 1024, diskGb: 16 }]],
    "POST /proxmox/1/guests/201/size": [[202, { ...job, state: "running", finishedAt: 0 }]],
  });
  const onSent = vi.fn();
  const view = render(<ResizePanel id={1} guest={container} busy={false} onSent={onSent} onClose={() => {}} />);
  await screen.findByLabelText("Disk (GB)");
  type("CPU cores", "2");
  type("Memory (MB)", "1024");
  type("Disk (GB)", "16");
  type("Name of the container", "pihole");
  type("Your password", "correct horse battery");
  await press("Resize");
  await vi.waitFor(() => expect(onSent).toHaveBeenCalledTimes(1));
  // The page reports the job as running, then as over.
  view.rerender(<ResizePanel id={1} guest={container} busy={true} onSent={onSent} onClose={() => {}} />);
  expect(screen.getByText("Proxmox is growing the disk…")).toBeTruthy();
  view.rerender(<ResizePanel id={1} guest={container} busy={false} onSent={onSent} onClose={() => {}} />);
  expect(await screen.findByText("Done. pihole (201) now has 2 CPU cores, 1024 MB of memory and a disk of 16 GB.")).toBeTruthy();
});
