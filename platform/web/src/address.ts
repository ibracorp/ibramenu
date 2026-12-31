import { useEffect, useRef, useState, useSyncExternalStore } from "react";

/**
 * The address of what is on the screen. A page, a server on it and what is
 * open for that server each have an address, so that Back, a reload, a
 * bookmark and a link sent to someone else all lead to the same place:
 *
 *   /proxmox/1                  the Proxmox server with the number 1
 *   /proxmox/1/105              guest 105 on it
 *   /proxmox/1/105/snapshots    the snapshots of that guest (or backups)
 *   /linux/3                    the Linux server with the number 3
 *   /linux/3/docker             its Docker panel (or services, updates, usage)
 *   /maintenance/report/12      the report of run 12
 *   /maintenance/report/12/servers   that report by server (or checks)
 *
 * An address can also ask a question that the page then puts to the person, and
 * nothing happens until they answer:
 *
 *   /linux/3/reboot             "Reboot this server?" (or shutdown)
 *   /proxmox/1/105/reboot       "Restart this guest?" (or shutdown)
 *   /linux#add                  the form that adds a server, opened
 */

/** The browser's address, split at the slashes: "/linux/3/docker" is ["linux", "3", "docker"]. */
export function parts(path: string): string[] {
  return path.split("/").filter(Boolean);
}

/** Tells the app when the address changes: Back, Forward, or a move inside the app. */
function onMove(moved: () => void) {
  window.addEventListener("popstate", moved);
  return () => window.removeEventListener("popstate", moved);
}

/**
 * The address as it is now. The part of the app that uses it is drawn again when it changes.
 * It listens from the moment the page is drawn, so a click that follows at once is not missed.
 */
export function usePath(): string {
  return useSyncExternalStore(onMove, () => window.location.pathname);
}

/** Goes to another address without loading the site again. Back returns to where the person was. */
export function goTo(to: string) {
  if (window.location.pathname === to) return;
  window.history.pushState(null, "", to);
  window.dispatchEvent(new PopStateEvent("popstate"));
}

const arrivedEvent = "ibramenu:arrived";

/**
 * Goes to an address and shows its page from the start, even if that page is already on the
 * screen. A page reads the address when it opens, so this is how the quick search opens a
 * panel or asks a question on the page the person is looking at.
 */
export function arrive(to: string) {
  const here = window.location.pathname + window.location.hash;
  if (here === to) window.history.replaceState(null, "", to);
  else window.history.pushState(null, "", to);
  window.dispatchEvent(new PopStateEvent("popstate"));
  window.dispatchEvent(new Event(arrivedEvent));
}

/** Counts the arrivals. A page that takes the count as its key starts again at each one. */
export function useArrivals(): number {
  const [count, setCount] = useState(0);
  useEffect(() => {
    const arrived = () => setCount((before) => before + 1);
    window.addEventListener(arrivedEvent, arrived);
    return () => window.removeEventListener(arrivedEvent, arrived);
  }, []);
  return count;
}

/**
 * Changes the address to match what was opened or closed on the page the
 * person is already on. Back then leaves the page, instead of closing panels
 * one by one.
 */
export function noteAddress(to: string) {
  if (window.location.pathname === to) return;
  window.history.replaceState(null, "", to);
  window.dispatchEvent(new PopStateEvent("popstate"));
}

/** A whole number from the address, or undefined if that part is something else. */
export function numberAt(path: string, index: number): number | undefined {
  const part = parts(path)[index];
  return part && /^[1-9]\d*$/.test(part) ? Number(part) : undefined;
}

/**
 * For a card that an address can name: whether the address named it when the
 * page opened, and a ref that brings the card into view if so. The card
 * marks itself with the class "target" while named is true.
 */
export function useArrival<T extends HTMLElement>(named: boolean) {
  const [arrived] = useState(named);
  const card = useRef<T>(null);
  useEffect(() => {
    // Newer browsers answer scrollIntoView with a promise, which must not be handed to React as a clean-up.
    if (arrived) void card.current?.scrollIntoView?.({ block: "start" });
  }, [arrived]);
  return { arrived, card };
}
