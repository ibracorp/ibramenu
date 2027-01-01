import { afterEach } from "vitest";

// Search words and filters are kept in the browser's tab. One test must not find those of another.
afterEach(() => window.sessionStorage.clear());
