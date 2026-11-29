import type { EnvState } from "./EnvState";
import type { EnvSupports } from "./EnvSupports";
import type { Grant } from "./Grant";

/**
 * `env.list`, `env.get`: a host as an environment.
 */
export type EnvInfo = { name: string, 
/**
 * `env://<name>`.
 */
uri: string, 
/**
 * The host's type: `ssh`, `managed`, `node` or `workstation`.
 */
kind: "ssh" | "managed" | "node" | "workstation" | (string & {}), state: EnvState, 
/**
 * The owner's user id.
 */
owner?: string, 
/**
 * The caller's level on it: `view`, `use` or `manage`.
 */
level?: Grant, os?: string, 
/**
 * The version of its controller.
 */
version?: string, supports: EnvSupports, 
/**
 * Why it is offline, starting or degraded.
 */
error?: string, };
