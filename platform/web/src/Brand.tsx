import type { ReactNode } from "react";
import { ThemeSwitch } from "./ThemeSwitch";

/** The small IBRAMENU mark: the first tile of the logo. */
export function Mark() {
  return (
    <svg className="mark" viewBox="0 0 32 32" aria-hidden="true">
      <defs>
        <linearGradient id="mark-gradient" x1="0" y1="0" x2="0" y2="1">
          <stop offset="0" stopColor="#ff1616" />
          <stop offset="1" stopColor="#db1b83" />
        </linearGradient>
      </defs>
      <rect width="32" height="32" rx="7" fill="url(#mark-gradient)" />
      <path d="M9 8h14v4h-5v8h5v4H9v-4h5v-8H9z" />
    </svg>
  );
}

/** The IBRAMENU logo in its tiles, for pages that have no navigation. */
export function Logo() {
  return (
    <div className="logo" role="img" aria-label="IBRAMENU">
      {[..."IBRAMENU"].map((letter, index) => (
        <span key={index} aria-hidden="true">
          {letter}
        </span>
      ))}
    </div>
  );
}

/** The frame of a page without navigation, such as signing in: the logo, the page and the footer. */
export function Entrance({ children }: { children: ReactNode }) {
  return (
    <div className="entrance">
      <ThemeSwitch />
      <main>
        <Logo />
        {children}
      </main>
      <Footer />
    </div>
  );
}

/** Says what kind of version this is, so that a report of a problem can name it. */
function stage(version: string) {
  if (version.includes("-preview")) return ", an early preview. Not for servers you depend on yet.";
  if (version.includes("-dev")) return ", built from the code in development.";
  return "";
}

/** The foot of every page. */
export function Footer({ version }: { version?: string }) {
  return (
    <footer>
      <p>
        Another fine product brought to you by{" "}
        <a href="https://ibracorp.io" target="_blank" rel="noreferrer">
          IBRACORP™
        </a>
      </p>
      {version && (
        <p>
          IBRAMENU {version}
          {stage(version)}
        </p>
      )}
      <p className="legal">
        Free software under the{" "}
        <a href="/license.txt" target="_blank" rel="noreferrer">
          GPL, version 3 or later
        </a>
        {" · "}
        <a href="/third-party-licenses.txt" target="_blank" rel="noreferrer">
          Built with
        </a>
        {" · "}
        <a href="https://github.com/ibracorp/ibramenu/blob/main/TRADEMARKS.md" target="_blank" rel="noreferrer">
          Names and logos
        </a>
      </p>
    </footer>
  );
}

const icons = {
  home: "M4 11l8-7 8 7M6 9.5V20h12V9.5M10 20v-6h4v6",
  proxmox: "M4 5h16v6H4zM4 13h16v6H4zM7.5 8h.01M7.5 16h.01",
  linux: "M4 5h16v14H4zM8 10l3 2.5L8 15M13 15h3",
  activity: "M3 12h4l3-7 4 14 3-7h4",
  docker: "M3 8l9-4 9 4-9 4zM3 8v8l9 4 9-4V8M12 12v8",
  apps: "M4 4h7v7H4zM13 4h7v7h-7zM4 13h7v7H4zM13 13h7v7h-7z",
  schedule: "M12 21a9 9 0 1 0 0-18 9 9 0 0 0 0 18zM12 7v5l3 2",
  add: "M12 5v14M5 12h14",
  backups: "M4 7c0-1.7 3.6-3 8-3s8 1.3 8 3-3.6 3-8 3-8-1.3-8-3zM4 7v10c0 1.7 3.6 3 8 3s8-1.3 8-3V7M4 12c0 1.7 3.6 3 8 3s8-1.3 8-3",
  alerts: "M6 16V11a6 6 0 0 1 12 0v5l2 2H4zM10 21h4",
  settings: "M4 7h9M17 7h3M4 17h3M11 17h9M15 4.5v5M9 14.5v5",
  more: "M4 7h16M4 12h16M4 17h16",
  search: "M11 18a7 7 0 1 0 0-14 7 7 0 0 0 0 14zM16 16l4.5 4.5",
  account: "M12 12a4 4 0 1 0 0-8 4 4 0 0 0 0 8zM4 20a8 8 0 0 1 16 0",
  light: "M12 16a4 4 0 1 0 0-8 4 4 0 0 0 0 8zM12 3v2M12 19v2M3 12h2M19 12h2M5.6 5.6L7 7M17 17l1.4 1.4M5.6 18.4L7 17M17 7l1.4-1.4",
  dark: "M20 14.5A8 8 0 1 1 9.5 4a6.5 6.5 0 0 0 10.5 10.5z",
  device: "M4 5h16v11H4zM9 20h6M12 16v4",
} as const;

/** A small line drawing beside a word. It says nothing by itself, so screen readers skip it. */
export function Icon({ name }: { name: keyof typeof icons }) {
  return (
    <svg className="icon" viewBox="0 0 24 24" aria-hidden="true">
      <path d={icons[name]} />
    </svg>
  );
}
