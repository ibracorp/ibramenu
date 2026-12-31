import { expect, test } from "vitest";
import { agentAddress, installCommand } from "./LinuxPage";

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
