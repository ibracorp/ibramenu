import { afterEach, expect, test, vi } from "vitest";
import { copyText } from "./copyText";

afterEach(() => {
  vi.unstubAllGlobals();
  Reflect.deleteProperty(document, "execCommand");
});

function oldWay(answer: boolean | Error) {
  const seen: string[] = [];
  Object.defineProperty(document, "execCommand", {
    configurable: true,
    value: (name: string) => {
      const field = document.activeElement as HTMLTextAreaElement;
      seen.push(`${name}: ${field.value.slice(field.selectionStart, field.selectionEnd)}`);
      if (answer instanceof Error) throw answer;
      return answer;
    },
  });
  return seen;
}

test("on a secure page the text goes to the clipboard", async () => {
  const writeText = vi.fn().mockResolvedValue(undefined);
  vi.stubGlobal("navigator", { clipboard: { writeText } });
  vi.stubGlobal("isSecureContext", true);
  expect(await copyText("curl one")).toBe(true);
  expect(writeText).toHaveBeenCalledWith("curl one");
});

test("over plain HTTP, where there is no clipboard, the selection is copied instead", async () => {
  vi.stubGlobal("navigator", {});
  vi.stubGlobal("isSecureContext", false);
  const seen = oldWay(true);
  expect(await copyText("curl two")).toBe(true);
  expect(seen).toEqual(["copy: curl two"]);
  expect(document.querySelector("textarea")).toBeNull();
});

test("a refused clipboard falls back to the older way", async () => {
  vi.stubGlobal("navigator", { clipboard: { writeText: vi.fn().mockRejectedValue(new Error("no")) } });
  vi.stubGlobal("isSecureContext", true);
  const seen = oldWay(true);
  expect(await copyText("curl three")).toBe(true);
  expect(seen).toEqual(["copy: curl three"]);
});

test("it says so when neither way works", async () => {
  vi.stubGlobal("navigator", {});
  vi.stubGlobal("isSecureContext", false);
  oldWay(false);
  expect(await copyText("curl four")).toBe(false);
  oldWay(new Error("not supported"));
  expect(await copyText("curl four")).toBe(false);
  expect(document.querySelector("textarea")).toBeNull();
});
