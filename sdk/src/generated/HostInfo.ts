import type { Behind } from "./Behind";
import type { HostMachine } from "./HostMachine";
import type { HostType } from "./HostType";
import type { Power } from "./Power";

export type HostInfo = { 
/**
 * Its id, which stays when it is renamed.
 */
id?: string, name: string, 
/**
 * Its SSH address.
 */
address: string, reachable: boolean, 
/**
 * Whether the host advertises a Parrot broker.
 */
agents: boolean, 
/**
 * The version of its rookeryd.
 */
version: string | null, api: number | null, 
/**
 * Why it is not reachable.
 */
error: string | null, 
/**
 * The rookery version its configuration was last applied with, when its
 * rookeryd says, which it does for a host applied since.
 */
applied: string | null, 
/**
 * What changed since then, when the server would apply something else now.
 */
behind: Behind | null, 
/**
 * The type its profile means it to be.
 */
type: HostType, 
/**
 * The type it was seen to be: what its controller's record says, `ssh`
 * when rookery logged in and found no controller. Absent when it could
 * not be asked.
 */
seen: HostType | null, 
/**
 * A rotation of a key it logs in with is not done on it yet.
 */
rotating: boolean, 
/**
 * Whether rookery can start and stop it, and whether it runs: running
 * when its controller answers, else as its provisioner said last.
 */
power: Power, 
/**
 * The machine a provisioner made for it, or one planned for it.
 */
machine: HostMachine | null, };
