const units = ["MiB", "GiB", "TiB", "PiB"];

/** Writes bytes the way Proxmox does, such as "5.0 GiB". */
export function formatBytes(bytes: number): string {
  let value = bytes / 2 ** 20;
  let unit = 0;
  while (value >= 1024 && unit < units.length - 1) {
    value /= 1024;
    unit++;
  }
  return `${value >= 100 || unit === 0 ? Math.round(value) : value.toFixed(1)} ${units[unit]}`;
}

/** Writes a part from 0 to 1 as a percentage. A little use is not shown as none. */
export function formatPart(part: number): string {
  const percent = part * 100;
  return percent > 0 && percent < 1 ? "under 1%" : `${Math.round(percent)}%`;
}

/** Writes how much of something is in use, such as "5.0 of 8.0 GiB (63%)". */
export function formatUse(used: number, total: number): string {
  if (total <= 0) return "";
  // Proxmox can report a little more than the total, for example for a
  // virtual machine that uses all of its memory.
  return `${formatBytes(used)} of ${formatBytes(total)} (${formatPart(Math.min(used / total, 1))})`;
}

/** Writes seconds as the largest whole unit, such as "12 days". */
export function formatUptime(seconds: number): string {
  for (const [name, length] of [["day", 86400], ["hour", 3600], ["minute", 60]] as const) {
    const count = Math.floor(seconds / length);
    if (count >= 1) return `${count} ${name}${count === 1 ? "" : "s"}`;
  }
  return seconds > 0 ? "under a minute" : "";
}

/** Writes a Unix time in the person's own language and time zone. */
export function formatTime(seconds: number): string {
  return new Date(seconds * 1000).toLocaleString(undefined, { dateStyle: "medium", timeStyle: "short" });
}
