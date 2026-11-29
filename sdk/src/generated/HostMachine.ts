
/**
 * The machine of a host, as rookery's record of the resource has it.
 */
export type HostMachine = { 
/**
 * rookery's id of the resource.
 */
resource: string, 
/**
 * The provisioner that made it, or is to make it.
 */
provisioner: string, 
/**
 * The provisioner's id of it; empty until it is made.
 */
external_id: string, 
/**
 * As last seen, or `planned` for one not asked for yet.
 */
state: string, };
