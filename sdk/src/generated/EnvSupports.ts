
/**
 * What a host can do, from its type and what its controller was seen to be.
 */
export type EnvSupports = { terminal: boolean, process: boolean, files: boolean, connect: boolean, 
/**
 * Whether the host runs a Parrot broker (`agents.connect`).
 */
agents?: boolean, checkouts: boolean, 
/**
 * A desktop on a virtual display (VNC on the host's loopback).
 */
desktop: boolean, 
/**
 * Sessions as `operator` or `root`, which need manage.
 */
privileged: boolean, 
/**
 * Sessions outlive the controller's connection and can be attached again.
 */
persistentSessions: boolean, 
/**
 * Plugins' app services can be placed on it.
 */
deploy: boolean, };
