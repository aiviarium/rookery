import type { AppServiceDev } from "./AppServiceDev";
import type { AppServiceEndpoint } from "./AppServiceEndpoint";
import type { AppServiceEnv } from "./AppServiceEnv";
import type { AppServiceGen } from "./AppServiceGen";
import type { AppServiceMethods } from "./AppServiceMethods";
import type { AppServiceReplicas } from "./AppServiceReplicas";
import type { AppServiceResources } from "./AppServiceResources";
import type { AppServiceStateKind } from "./AppServiceStateKind";

/**
 * One entry of the manifest's `services`: a server the plugin ships with.
 */
export type AppServiceDecl = { 
/**
 * Unique within the plugin; the service is `<plugin>.<id>`.
 */
id: string, title?: string, 
/**
 * A folder of the plugin with a Dockerfile (standalone Compose file).
 */
build?: string, 
/**
 * An image to pull instead of `build`.
 */
image?: string, 
/**
 * Where the service listens: `http` endpoints (the first is proxied and fetched), at most one `grpc`
 * endpoint (where the kernel invokes its methods), `tcp` ones. None for a service that only calls Rookery.
 */
endpoints: Array<AppServiceEndpoint>, 
/**
 * How many instances a placement may run.
 */
replicas: AppServiceReplicas, 
/**
 * The methods the kernel may invoke on the `grpc` endpoint, inline or as a path to a JSON file of the
 * same shape. The kernel reads the file when it loads the manifest, so a loaded manifest has them inline.
 */
methods?: AppServiceMethods, 
/**
 * JSON Schemas the methods' schemas refer to as `#/definitions/<name>`.
 */
definitions?: Record<string, unknown>, 
/**
 * What the service gets in its environment, by variable name.
 */
env: { [key in string]: AppServiceEnv }, 
/**
 * How `rookery dev` runs it.
 */
dev?: AppServiceDev, 
/**
 * The plugin works, with less, without it.
 */
optional: boolean, 
/**
 * A service of the plugin's `provides.services` that this one implements: a call to it
 * (`services.call`, `services.stream`, from a plugin or from another service) goes to the method of the same
 * name, with no host half in between. Its methods are the interface's, so the plugin has no host entry for it.
 */
provides?: string, state: AppServiceStateKind, 
/**
 * A hint for placement; external placement ignores it.
 */
resources?: AppServiceResources, 
/**
 * The file `rookery gen` writes for this service, so `rookery gen` needs no `--lang` or `--out` and `rookery dev`
 * regenerates it when the manifest changes (docs/platform-split.md, "Generated types"). The JSON key is
 * `gen`.
 */
gen?: AppServiceGen, };
