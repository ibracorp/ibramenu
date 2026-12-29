import { expect, test } from "vitest";
import css from "./style.css?raw";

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
