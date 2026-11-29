
export type CommandInfo = { id: string, plugin: string, title: string, description?: string, category?: string, icon?: string, 
/**
 * The params' JSON Schema, once known: the host reports it when the plugin activates.
 */
params?: Record<string, unknown>, };
