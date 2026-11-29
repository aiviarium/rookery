import type { ActionConfirm } from "./ActionConfirm";
import type { ActionTarget } from "./ActionTarget";

/**
 * An action with more than a command's id. It runs a `command` or changes fields with `set`, not both.
 */
export type ActionDetail = { 
/**
 * A stable name for the action, needed to tell two `set` actions apart. The command's id otherwise.
 */
id?: string, 
/**
 * What the menu says. Required for `set`; the command's title otherwise.
 */
title?: string, icon?: string, 
/**
 * A command, by id, run with `{ ids }` and the values of the form its params schema makes.
 */
command?: string, 
/**
 * Fields to write on each row, as the signed-in user. The store checks constraints and transitions, and the
 * action is offered only for rows where every `enum` field it sets has a transition to the value (or is
 * already there).
 */
set?: Record<string, unknown>, 
/**
 * Ask before running.
 */
confirm?: ActionConfirm, 
/**
 * Destructive: last in the menu, in the danger style, and it always asks.
 */
danger: boolean, 
/**
 * A filter over the row: the action is offered only for rows that match.
 */
when?: Record<string, unknown>, target: ActionTarget, 
/**
 * Also offered for a selection of several rows (default). `false` for an action about one row.
 */
bulk: boolean, };
