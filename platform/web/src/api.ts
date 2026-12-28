export type Session =
  | { state: "setup" }
  | { state: "signed-out" }
  | { state: "signed-in"; name: string; version: string };

/** A problem that the server explains in words meant for the person. */
export class Problem extends Error {}

async function send<T>(method: string, path: string, body?: object, signal?: AbortSignal): Promise<T> {
  let response: Response;
  let answer: unknown;
  try {
    response = await fetch(`/api/v1${path}`, {
      method,
      signal,
      headers: body && { "Content-Type": "application/json" },
      body: body && JSON.stringify(body),
    });
    answer = await response.json();
  } catch {
    throw new Problem("The server does not answer. Check that it is running, then try again.");
  }
  if (!response.ok) {
    const { error } = answer as { error?: string };
    throw new Problem(error ?? `The server answered with code ${response.status}.`);
  }
  return answer as T;
}

export const getSession = (signal?: AbortSignal) => send<Session>("GET", "/session", undefined, signal);

export const setUp = (code: string, name: string, password: string) =>
  send<Session>("POST", "/setup", { code, name, password });

export const signIn = (name: string, password: string) =>
  send<Session>("POST", "/session", { name, password });

export const signOut = () => send<Session>("DELETE", "/session");
