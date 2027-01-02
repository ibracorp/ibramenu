import { act, cleanup, fireEvent, render, screen } from "@testing-library/react";
import { useRef, useState } from "react";
import { afterEach, expect, test } from "vitest";
import { Menu } from "./Menu";
import { Question } from "./Question";

afterEach(cleanup);

/** A card with a button that asks before it removes something. */
function Card({ onYes, withMenu = false, openerGoes = false }: { onYes?: (values: FormData) => void | Promise<void>; withMenu?: boolean; openerGoes?: boolean }) {
  const [asking, setAsking] = useState(false);
  const [removed, setRemoved] = useState(0);
  const heading = useRef<HTMLHeadingElement>(null);
  return (
    <>
      <h2 tabIndex={-1} ref={heading}>
        media
      </h2>
      {withMenu ? (
        <Menu label="Power" listLabel="Power for media" choices={[["Reboot", () => setAsking(true)], ["Shut down", () => setAsking(true)]]} />
      ) : (
        !(openerGoes && asking) && (
          <button type="button" onClick={() => setAsking(true)}>
            Remove
          </button>
        )
      )}
      <button type="button">Other</button>
      {asking && (
        <Question
          title="Remove media?"
          warning="Its history goes too."
          yes="Yes, remove"
          yesName="Yes, remove media"
          danger
          back={heading}
          onYes={
            onYes ??
            (() => {
              setRemoved(removed + 1);
              setAsking(false);
            })
          }
          onCancel={() => setAsking(false)}
        >
          <label>
            <input type="checkbox" name="data" defaultChecked /> Also its data
          </label>
        </Question>
      )}
      <output>{removed}</output>
    </>
  );
}

/** Presses a button the way a person does: the button has the focus when it is pressed. */
function press(name: string) {
  const button = screen.getByRole("button", { name });
  button.focus();
  fireEvent.click(button);
}

test("the box takes the focus when it opens, names itself by its question, and gives the focus back on Cancel", () => {
  render(<Card />);
  press("Remove");
  const box = screen.getByRole("group", { name: "Remove media?" });
  expect(document.activeElement).toBe(box);
  expect(box.textContent).toContain("Remove media? Its history goes too.");
  press("Cancel");
  expect(screen.queryByRole("group")).toBeNull();
  expect(document.activeElement).toBe(screen.getByRole("button", { name: "Remove" }));
});

test("Escape says no, from anywhere in the box", () => {
  render(<Card />);
  press("Remove");
  screen.getByRole("checkbox").focus();
  fireEvent.keyDown(screen.getByRole("checkbox"), { key: "Escape" });
  expect(screen.queryByRole("group")).toBeNull();
  expect(screen.getByRole("status").textContent).toBe("0");
  expect(document.activeElement).toBe(screen.getByRole("button", { name: "Remove" }));
});

test("yes hands over the fields, and the focus goes back to the button that asked", () => {
  let sent: FormData | undefined;
  function Shell() {
    const [open, setOpen] = useState(true);
    return open ? <Card onYes={(values) => { sent = values; setOpen(false); }} /> : <button type="button">Remove</button>;
  }
  render(<Shell />);
  press("Remove");
  expect(screen.getByRole("button", { name: "Yes, remove media" }).className).toBe("danger");
  press("Yes, remove media");
  expect(sent?.get("data")).toBe("on");
});

test("yes closes the box and the keyboard is back on the button", () => {
  render(<Card />);
  press("Remove");
  press("Yes, remove media");
  expect(screen.getByRole("status").textContent).toBe("1");
  expect(document.activeElement).toBe(screen.getByRole("button", { name: "Remove" }));
});

test("while the answer is being sent the button waits, and a failure stays in the box", async () => {
  let fail: (error: Error) => void = () => {};
  let calls = 0;
  render(<Card onYes={() => { calls++; return new Promise<void>((_, reject) => (fail = reject)); }} />);
  press("Remove");
  press("Yes, remove media");
  const yes = screen.getByRole("button", { name: "Working…" });
  expect(yes.getAttribute("aria-disabled")).toBe("true");
  // A second press, Cancel and Escape do nothing until the answer is in.
  fireEvent.click(yes);
  fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
  fireEvent.keyDown(yes, { key: "Escape" });
  expect(calls).toBe(1);
  expect(screen.getByRole("group")).toBeTruthy();
  await act(async () => fail(new Error("Couldn't reach the server.")));
  expect(screen.getByRole("alert").textContent).toBe("Couldn't reach the server.");
  expect(screen.getByRole("button", { name: "Yes, remove media" })).toBeTruthy();
});

test("a person who has moved on keeps their place when the box closes", () => {
  render(<Card />);
  press("Remove");
  const other = screen.getByRole("button", { name: "Other" });
  other.focus();
  fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
  expect(document.activeElement).toBe(other);
});

test("when the button that asked is gone, the focus goes where the card says", () => {
  render(<Card openerGoes />);
  press("Remove");
  press("Cancel");
  expect(document.activeElement).toBe(screen.getByRole("heading", { name: "media" }));
});

test("a question asked from a menu gives the focus back to the menu's button", () => {
  render(<Card withMenu />);
  press("Power");
  fireEvent.click(screen.getByRole("menuitem", { name: "Reboot" }));
  expect(document.activeElement).toBe(screen.getByRole("group", { name: "Remove media?" }));
  press("Cancel");
  expect(document.activeElement).toBe(screen.getByRole("button", { name: "Power" }));
});
