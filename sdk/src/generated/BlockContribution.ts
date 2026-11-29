import type { BlockWidthPolicy } from "./BlockWidthPolicy";

/**
 * A block type for the shared document editor. The client half renders it with `rookery.blocks.register`;
 * a document keeps a block's data when its plugin is disabled or missing and shows a placeholder.
 */
export type BlockContribution = { 
/**
 * `<plugin>.<name>`.
 */
id: string, 
/**
 * Shown in the `/` insert menu.
 */
title: string, description?: string, icon?: string, 
/**
 * More words the `/` menu matches.
 */
keywords?: Array<string>, 
/**
 * A JSON Schema of an object: the block's attributes. Its `default`s make a new block's attributes.
 */
attrs?: Record<string, unknown>, 
/**
 * Plain text for search and the plain-text rendering, with `{name}` replaced by attribute `name`.
 */
text?: string, 
/**
 * Markdown export in the same template form; `text` is used when absent.
 */
markdown?: string, 
/**
 * How wide the block may be in a page: its default, the widths a person may choose, or one it forces.
 */
width?: BlockWidthPolicy, };
