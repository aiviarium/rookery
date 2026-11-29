import type { BlockWidth } from "./BlockWidth";

/**
 * A block type's width policy. `force` fixes the width and excludes the others; otherwise `allowed` is what
 * the block menu offers and `default` a new block's width (the first allowed one when absent).
 */
export type BlockWidthPolicy = { default?: BlockWidth, allowed?: Array<BlockWidth>, force?: BlockWidth, };
