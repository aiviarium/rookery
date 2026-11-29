import type { AppServiceEndpointKind } from "./AppServiceEndpointKind";

export type AppServiceEndpoint = { name: string, kind: AppServiceEndpointKind, 
/**
 * The port the service listens on inside its container (Compose). `rookery dev` picks its own.
 */
port: number, 
/**
 * A path that answers 2xx while the service is up.
 */
health?: string, 
/**
 * Serve the endpoint only on an origin of its own, `<service>--<plugin>.<ROOKERY_SERVICE_HOST>`, which the page
 * opens with a one-time ticket (docs/platform-split.md, "Origins"). For content not written for the app. Only
 * the service's first `http` endpoint may set it.
 */
isolate?: boolean, };
