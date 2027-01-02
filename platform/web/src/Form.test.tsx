import { act, cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, test } from "vitest";
import { CheckedForm, Field, Form, sameAs, ZoneField, zoneChoices } from "./Form";

afterEach(cleanup);

const type = (label: string, text: string) => fireEvent.change(screen.getByLabelText(label), { target: { value: text } });
const leave = (label: string) => fireEvent.blur(screen.getByLabelText(label));
const said = (label: string) => {
  const field = screen.getByLabelText(label);
  const ids = (field.getAttribute("aria-describedby") ?? "").split(" ");
  const problem = ids.map((id) => document.getElementById(id)).find((one) => one?.getAttribute("role") === "alert");
  return field.getAttribute("aria-invalid") === "true" ? problem?.textContent : undefined;
};

function account(sent: FormData[] = []) {
  render(
    <Form button="Create account" onSend={async (values) => void sent.push(values)}>
      <Field name="name" label="Name" />
      <Field name="password" label="Password" type="password" minLength={12} hint="At least 12 characters." />
      <Field name="repeat" label="Confirm password" type="password" check={sameAs("password", "The two passwords don't match.")} />
      <Field name="note" label="Note" required={false} />
      <Field name="keep" label="Backups to keep" type="number" min={1} max={60} defaultValue={7} />
    </Form>,
  );
  return sent;
}

test("a field keeps quiet while it is typed in, and says what is wrong once it is left", () => {
  account();
  type("Password", "short");
  expect(said("Password")).toBeUndefined();
  leave("Password");
  expect(said("Password")).toBe("Use at least 12 characters. That's 5 so far.");
  // The message goes as soon as the field is fine, without leaving it again.
  type("Password", "correct horse battery");
  expect(said("Password")).toBeUndefined();
  // The browser's own bubbles are off.
  expect(screen.getByLabelText("Password").closest("form")?.noValidate).toBe(true);
});

test("the button sends nothing while a field is wrong: every field says so and the first one gets the focus", async () => {
  const sent = account();
  type("Password", "correct horse battery");
  type("Confirm password", "correct horse batterx");
  fireEvent.click(screen.getByRole("button", { name: "Create account" }));
  expect(sent).toHaveLength(0);
  expect(said("Name")).toBe("This can't be left empty.");
  expect(said("Confirm password")).toBe("The two passwords don't match.");
  expect(said("Note")).toBeUndefined();
  expect(document.activeElement).toBe(screen.getByLabelText("Name"));

  // A field that depends on another looks again when the other one changes.
  type("Password", "correct horse batterx");
  expect(said("Confirm password")).toBeUndefined();
  type("Name", "ada");
  await act(async () => void fireEvent.click(screen.getByRole("button", { name: "Create account" })));
  expect(sent).toHaveLength(1);
  expect(sent[0]?.get("name")).toBe("ada");
});

test("numbers, email addresses and web addresses are checked in plain words", () => {
  render(
    <CheckedForm onSubmit={() => {}}>
      <Field name="keep" label="Backups to keep" type="number" min={1} max={60} />
      <Field name="port" label="Port" type="number" min={1} />
      <Field name="mail" label="Email" type="email" />
      <Field name="hook" label="Webhook" type="url" />
      <Field name="spaces" label="Name" />
      <button type="submit">Save</button>
    </CheckedForm>,
  );
  type("Backups to keep", "90");
  type("Port", "0");
  type("Email", "ada");
  type("Webhook", "example.com/hook");
  type("Name", "   ");
  fireEvent.click(screen.getByRole("button", { name: "Save" }));
  expect(said("Backups to keep")).toBe("Enter a number from 1 to 60.");
  expect(said("Port")).toBe("Enter 1 or more.");
  expect(said("Email")).toBe("Enter an email address, such as name@example.com.");
  expect(said("Webhook")).toBe("Enter an address that starts with http:// or https://.");
  expect(said("Name")).toBe("This can't be left empty.");
});

test("what the page or the server says about a field goes before the field's own check", () => {
  render(
    <CheckedForm onSubmit={() => {}}>
      <Field name="name" label="Name" problem="That name is taken." defaultValue="ada" />
    </CheckedForm>,
  );
  expect(said("Name")).toBe("That name is taken.");
});

test("a field outside a checked form still speaks up once it is left", () => {
  render(<Field name="alone" label="Name" missing="Give it a name." />);
  leave("Name");
  expect(said("Name")).toBe("Give it a name.");
});

test("the time zone is chosen from a list that starts with this device's zone and holds the saved one", () => {
  let chosen = "";
  render(<ZoneField name="zone" value="Pacific/Chatham" onChange={(zone) => (chosen = zone)} />);
  const list = screen.getByLabelText("Time zone") as HTMLSelectElement;
  expect(list.value).toBe("Pacific/Chatham");
  expect(list.options[0]?.textContent).toMatch(/ \(this device\)$/);
  expect(zoneChoices("Mars/Olympus")).toContain("Mars/Olympus");
  expect(zoneChoices()).toContain("UTC");
  expect(zoneChoices().length).toBeGreaterThan(100);
  expect(new Set(zoneChoices()).size).toBe(zoneChoices().length);
  fireEvent.change(list, { target: { value: "UTC" } });
  expect(chosen).toBe("UTC");
});
