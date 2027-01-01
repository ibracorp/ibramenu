import { expect, test } from "vitest";
import css from "./style.css?raw";

test("the stylesheet was read", () => {
  expect(css.length).toBeGreaterThan(10_000);
});

// A missing brace does not stop the build: the browser quietly reads every
// rule after it as part of the rule before, and none of them apply.
test("every rule in the stylesheet is closed", () => {
  const rules = css.replace(/\/\*[\s\S]*?\*\//g, "");
  let depth = 0;
  let deepest = 0;
  for (const letter of rules) {
    if (letter === "{") deepest = Math.max(deepest, ++depth);
    if (letter === "}") depth--;
    expect(depth).toBeGreaterThanOrEqual(0);
  }
  expect(depth).toBe(0);
  // Rules sit inside at most one @media or @keyframes block.
  expect(deepest).toBeLessThanOrEqual(2);
});

// The spinner used to hang on role="status", so "Your password has been
// changed" and every other finished message had a ring that turned for ever.
test("the spinner is asked for by its class, and only where something is announced", () => {
  expect(css).not.toMatch(/\[role="status"\][^{]*::before/);
  expect(css).toMatch(/\.working::before\s*\{/);
  const pages = import.meta.glob("./*.tsx", { query: "?raw", import: "default", eager: true }) as Record<string, string>;
  let spinners = 0;
  for (const [file, source] of Object.entries(pages)) {
    if (file.includes(".test.")) continue;
    // Every tag that can get the class also has the role, so a screen reader hears what is going on.
    for (const tag of source.match(/<[a-z]+\b[^<]*?\bworking\b[^<]*?>/g) ?? []) {
      spinners++;
      expect(tag, file).toMatch(/role=(\{[^}]*"status"[^}]*\}|"status")/);
    }
    // A message that is marked good or bad for certain has finished.
    for (const tag of source.match(/<[a-z]+ role="status" className="(good|bad)[^>]*>/g) ?? []) expect(tag, file).not.toContain("working");
  }
  expect(spinners).toBeGreaterThan(40);
});
