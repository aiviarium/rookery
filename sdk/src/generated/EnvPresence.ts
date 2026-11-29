import type { PresenceUser } from "./PresenceUser";

/**
 * `env.presence`: who is on a host. Terminals are their owner's, so this is how someone with
 * `view` learns that another person works there, without seeing what they do.
 */
export type EnvPresence = { users: Array<PresenceUser>, };
