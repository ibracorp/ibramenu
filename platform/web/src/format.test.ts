import { expect, test } from "vitest";
import { formatBytes, formatPart, formatUptime, formatUse } from "./format";

test("writes sizes", () => {
  expect(formatBytes(0)).toBe("0 MiB");
  expect(formatBytes(96 * 2 ** 20)).toBe("96 MiB");
  expect(formatBytes(5 * 2 ** 30)).toBe("5.0 GiB");
  expect(formatBytes(700 * 2 ** 30)).toBe("700 GiB");
  expect(formatBytes(2000 * 2 ** 30)).toBe("2.0 TiB");
  expect(formatBytes(2 ** 70)).toBe("1048576 PiB");
});

test("writes use", () => {
  expect(formatPart(0)).toBe("0%");
  expect(formatPart(0.004)).toBe("under 1%");
  expect(formatPart(0.125)).toBe("13%");
  expect(formatUse(5 * 2 ** 30, 8 * 2 ** 30)).toBe("5.0 GiB of 8.0 GiB (63%)");
  expect(formatUse(4.04 * 2 ** 30, 4 * 2 ** 30)).toBe("4.0 GiB of 4.0 GiB (100%)");
  expect(formatUse(0, 0)).toBe("");
});

test("writes uptime", () => {
  expect(formatUptime(0)).toBe("");
  expect(formatUptime(30)).toBe("under a minute");
  expect(formatUptime(60)).toBe("1 minute");
  expect(formatUptime(3600 * 30)).toBe("1 day");
  expect(formatUptime(86400 * 40 + 7200)).toBe("40 days");
});
