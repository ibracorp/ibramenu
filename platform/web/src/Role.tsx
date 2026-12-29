import { createContext, useContext } from "react";

/**
 * What the person who is signed in may do. A viewer looks, an operator also
 * runs what is connected, and an administrator may do everything.
 */
export type Role = "admin" | "operator" | "viewer";

/** How the pages name each role. */
export const roleWords: Record<Role, string> = { admin: "Administrator", operator: "Operator", viewer: "Viewer" };

/** The role of the person who is signed in. */
export const RoleContext = createContext<Role>("admin");

/**
 * Says what to offer the person. The pages leave out what their role may not
 * do; the server checks every request on its own, whatever a page shows.
 */
export function useCan() {
  const role = useContext(RoleContext);
  return { operate: role !== "viewer", admin: role === "admin", role };
}

/** Stands where something would be offered to an administrator. */
export function AdminOnly({ children }: { children: string }) {
  return <p className="muted">{children}</p>;
}
