import { expect, test } from "vitest";
import { agentAddress, dockerCommand, installCommand } from "./LinuxPage";

test("reads the address of this IBRAMENU", () => {
  expect(agentAddress("ibramenu.lan", "8443")).toBe("https://ibramenu.lan:8443");
  expect(agentAddress(" 192.0.2.20 ", "9443")).toBe("https://192.0.2.20:9443");
  expect(agentAddress("https://ibramenu.lan:7000/", "8443")).toBe("https://ibramenu.lan:7000");
  expect(agentAddress("[2001:db8::1]", "8443")).toBe("https://[2001:db8::1]:8443");
  for (const bad of ["", "http://ibramenu.lan", "ibramenu.lan/path", "user@ibramenu.lan", "a b", "x?y=1", "$(id)"]) {
    expect(agentAddress(bad, "8443"), bad).toBeUndefined();
  }
});

test("quotes what goes into the command", () => {
  expect(installCommand("https://a:1", "p'in", "co de")).toContain("--pin 'p'\\''in' --code 'co de' --system read-only");
});

test("the command can install Docker too, and Docker alone", () => {
  expect(installCommand("https://a:1", "pin", "code")).toMatch(/--docker read-only$/);
  expect(installCommand("https://a:1", "pin", "code", true)).toMatch(/--system read-only --services read-only --docker manage --with-docker$/);
  expect(dockerCommand("https://a:1", "p'in")).toBe(
    "curl -fsSk --pinnedpubkey 'p'\\''in' 'https://a:1'/agent/v1/install.sh | $(command -v sudo) sh -s -- --only-docker",
  );
});
