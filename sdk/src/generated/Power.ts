import type { PowerState } from "./PowerState";

/**
 * How a host is started and stopped, and whether it runs. A host a
 * provisioner made is started and stopped through it, when its kind can;
 * any other declares in its profile's `power` how it is stopped.
 */
export type Power = { 
/**
 * Whether rookery can start it.
 */
start: boolean, 
/**
 * Whether rookery can stop it.
 */
stop: boolean, 
/**
 * Whether it runs: what its controller or its provisioner said last.
 */
state: PowerState, 
/**
 * What starts it: `provisioner`, or empty when nothing does.
 */
start_by?: string, 
/**
 * What stops it: `provisioner`, `controller`, or empty when nothing does.
 */
stop_by?: string, };
