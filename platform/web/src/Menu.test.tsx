import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, test } from "vitest";
import { Menu } from "./Menu";

afterEach(cleanup);

function power(chosen: string[] = [], more: { current?: string; disabled?: boolean } = {}) {
  render(
    <>
      <Menu
        label="Power"
        listLabel="Power for media"
        choices={["Reboot", "Shut down", "Start"].map((name) => [name, () => chosen.push(name)])}
        {...more}
      />
      <button type="button">Other</button>
    </>,
  );
  return screen.getByRole("button", { name: "Power" });
}

const key = (name: string) => fireEvent.keyDown(document.activeElement as Element, { key: name });
const focused = () => document.activeElement?.textContent;

test("the list takes the focus when it opens, and the arrow keys, Home and End move through it", () => {
  const button = power();
  button.focus();
  fireEvent.click(button);
  expect(focused()).toBe("Reboot");
  key("ArrowDown");
  expect(focused()).toBe("Shut down");
  key("End");
  expect(focused()).toBe("Start");
  key("ArrowDown");
  expect(focused()).toBe("Reboot");
  key("ArrowUp");
  expect(focused()).toBe("Start");
  key("Home");
  expect(focused()).toBe("Reboot");
});

test("Escape closes the list and the focus is back on the button", () => {
  const button = power();
  button.focus();
  fireEvent.click(button);
  key("Escape");
  expect(screen.queryByRole("menu")).toBeNull();
  expect(document.activeElement).toBe(button);
});

test("the arrow keys open the list from the button: down at the first choice, up at the last", () => {
  const button = power();
  button.focus();
  key("ArrowDown");
  expect(focused()).toBe("Reboot");
  key("Escape");
  key("ArrowUp");
  expect(focused()).toBe("Start");
});

test("a choice closes the list, puts the focus back on the button and then does its work", () => {
  const chosen: string[] = [];
  const button = power(chosen);
  button.focus();
  fireEvent.click(button);
  key("ArrowDown");
  fireEvent.click(document.activeElement as Element);
  expect(chosen).toEqual(["Shut down"]);
  expect(screen.queryByRole("menu")).toBeNull();
  expect(document.activeElement).toBe(button);
});

test("a list with one choice in force opens at that choice", () => {
  const button = power([], { current: "Shut down" });
  fireEvent.click(button);
  expect(focused()).toBe("Shut down");
  expect(screen.getByRole("menuitemradio", { name: "Shut down" }).getAttribute("aria-checked")).toBe("true");
});

test("Tab and a press elsewhere close the list without taking the focus back", () => {
  const button = power();
  fireEvent.click(button);
  key("Tab");
  expect(screen.queryByRole("menu")).toBeNull();
  fireEvent.click(button);
  const other = screen.getByRole("button", { name: "Other" });
  other.focus();
  fireEvent.mouseDown(other);
  expect(screen.queryByRole("menu")).toBeNull();
  expect(document.activeElement).toBe(other);
});

test("a menu that is switched off doesn't open, by mouse or by keyboard", () => {
  const button = power([], { disabled: true });
  fireEvent.click(button);
  button.focus();
  key("ArrowDown");
  expect(screen.queryByRole("menu")).toBeNull();
});
