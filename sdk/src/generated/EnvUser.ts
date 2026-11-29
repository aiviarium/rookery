
/**
 * The account a terminal runs as. Anything but `agent` needs manage on the host.
 */
export type EnvUser = "agent" | "operator" | "root";
