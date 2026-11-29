
/**
 * `replicas`: how many instances of the service a placement may run.
 */
export type AppServiceReplicas = { 
/**
 * The service is `ready` when at least this many replicas are.
 */
min: number, max: number, };
