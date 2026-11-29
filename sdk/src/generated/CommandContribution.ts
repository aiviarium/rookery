import type { ServiceHandler } from "./ServiceHandler";

/**
 * A named action. It appears in the command palette; the host half registers its handler.
 */
export type CommandContribution = { 
/**
 * `<plugin>.<name>`.
 */
id: string, title: string, description?: string, 
/**
 * Shown before the title in the palette: "Hello: Greet someone".
 */
category?: string, icon?: string, 
/**
 * A method of one of the plugin's app services that runs the command instead of the host half. Its
 * params schema is the method's.
 */
handler?: ServiceHandler, };
