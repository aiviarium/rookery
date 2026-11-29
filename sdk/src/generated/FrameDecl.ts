import type { FrameAllow } from "./FrameAllow";

/**
 * A page of one of the plugin's services, shown in a view or a widget (docs/platform-split.md, "Frame views in the
 * manifest"). The shell loads it from the service's proxy and the page talks to Rookery through `/rookery/embed.js`;
 * what it may call there is the plugin's `contributes.rpc`, not a list of the frame's.
 */
export type FrameDecl = { 
/**
 * A service of this plugin.
 */
service: string, 
/**
 * An `http` endpoint of the service. The service's first `http` endpoint when missing.
 */
endpoint?: string, 
/**
 * Inside the endpoint, starting with `/`. `{name}` is filled from the view's route parameters. `/` when
 * missing.
 */
path?: string, 
/**
 * Browser permissions for the frame.
 */
allow?: Array<FrameAllow>, };
