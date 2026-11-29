
/**
 * A default key for a command. Keys are written `mod+shift+h`; `mod` is Ctrl, or Cmd on macOS.
 */
export type KeybindingContribution = { command: string, key: string, 
/**
 * The command's params, for commands that need them.
 */
params?: Record<string, unknown>, };
