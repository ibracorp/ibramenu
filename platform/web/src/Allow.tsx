/** Where the installer puts the agent on a Linux server. */
export const agentProgram = "/usr/local/lib/ibramenu-agent/ibramenu-agent";

/**
 * The command that changes what a Linux server allows, such as "docker=manage".
 * It is run on that server as root: nothing that IBRAMENU sends can change a limit.
 */
export function AllowCommand({ change }: { change: string }) {
  return (
    <code className="wrap">
      {agentProgram} allow {change}
    </code>
  );
}
