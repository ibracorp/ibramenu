export interface Health {
  status: string;
  version: string;
}

/** Asks the server whether it and its database work. */
export async function getHealth(signal?: AbortSignal): Promise<Health> {
  const response = await fetch("/api/v1/health", { signal });
  // The server also explains a database problem in this form, with code 503.
  if (!response.ok && response.status !== 503) {
    throw new Error(`The server answered with code ${response.status}`);
  }
  return (await response.json()) as Health;
}
