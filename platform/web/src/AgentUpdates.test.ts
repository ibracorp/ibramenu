import { expect, test } from "vitest";
import guide from "../../docs/linux-servers.md?raw";
import { replaceCommand } from "./AgentUpdates";

test("the command that replaces an agent by hand is the one in the guide, which a real machine runs in the tests", () => {
  const block = /<!-- replace-agent -->\n```bash\n([\s\S]*?)\n```\n<!-- \/replace-agent -->/.exec(guide);
  expect(block?.[1]).toBe(replaceCommand);
});
