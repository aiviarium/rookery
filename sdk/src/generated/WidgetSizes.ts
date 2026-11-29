import type { GridSize } from "./GridSize";

/**
 * What sizes a widget takes on the grid. Resizing stays between `min` and `max`.
 */
export type WidgetSizes = { 
/**
 * The size a new widget starts at.
 */
default: GridSize, 
/**
 * The smallest size it is usable at. One cell when missing.
 */
min?: GridSize, 
/**
 * The largest size it has a use for. The whole grid's width, six rows high, when missing.
 */
max?: GridSize, };
