import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, test } from "vitest";
import { PageHead } from "./PageHead";

afterEach(cleanup);

const form = <p>The form</p>;

test("keeps the form closed behind the button while there is something to list", () => {
  render(
    <PageHead title="Linux servers" add="Add a server">
      {form}
    </PageHead>,
  );
  const button = screen.getByRole("button", { name: "Add a server" });
  expect(button.getAttribute("aria-expanded")).toBe("false");
  expect(screen.queryByText("The form")).toBeNull();

  fireEvent.click(button);
  expect(button.getAttribute("aria-expanded")).toBe("true");
  expect(screen.getByText("The form")).toBeTruthy();

  fireEvent.click(button);
  expect(screen.queryByText("The form")).toBeNull();
});

test("starts open while the list is empty, and stays open when the first one is added", () => {
  const { rerender } = render(
    <PageHead title="Linux servers" add="Add a server" startOpen>
      {form}
    </PageHead>,
  );
  expect(screen.getByText("The form")).toBeTruthy();

  // The form may still show the answer to what was just added, such as a warning.
  rerender(
    <PageHead title="Linux servers" add="Add a server" startOpen={false}>
      {form}
    </PageHead>,
  );
  expect(screen.getByText("The form")).toBeTruthy();

  fireEvent.click(screen.getByRole("button", { name: "Add a server" }));
  expect(screen.queryByText("The form")).toBeNull();
});

test("has no button for people who can't add", () => {
  render(<PageHead title="Linux servers">{form}</PageHead>);
  expect(screen.getByRole("heading", { name: "Linux servers" })).toBeTruthy();
  expect(screen.queryByRole("button")).toBeNull();
  expect(screen.queryByText("The form")).toBeNull();
});

test("an address that ends in #add opens the form, and a reload shows the page as usual", () => {
  window.history.replaceState(null, "", "/linux#add");
  render(
    <PageHead title="Linux servers" add="Add a server">
      {form}
    </PageHead>,
  );
  expect(screen.getByText("The form")).toBeTruthy();
  expect(window.location.hash).toBe("");
  window.history.replaceState(null, "", "/");
});
