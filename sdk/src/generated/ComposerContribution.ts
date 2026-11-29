
/**
 * A composer contribution (`contributes.composer`): a `/` command, an `@` provider or a `$` skill.
 */
export type ComposerContribution = { 
/**
 * `command`, `mention` or `skill`.
 */
type: string, 
/**
 * `<plugin>.<name>`.
 */
id: string, title: string, description?: string, icon?: string, 
/**
 * For `command`: the plugin command it runs, with `{ session, text }`.
 */
command?: string, 
/**
 * For `command` and `skill`: text sent to the agent instead (a prompt template; `{input}` is what
 * follows the chip).
 */
prompt?: string, 
/**
 * For `mention`: the entity schemes it offers.
 */
schemes?: Array<string>, };
