
/**
 * `app` in `plugin.json`: the plugin as a product of its own (docs/apps.md).
 */
export type AppManifest = { 
/**
 * The window title, the sign-in page and the web manifest's name.
 */
title: string, 
/**
 * An image file in the plugin folder: the favicon and the app icon.
 */
icon: string, 
/**
 * The default accent colour in app mode (`#rrggbb`).
 */
accent?: string, 
/**
 * The view `/` opens in app mode: one of this plugin's views.
 */
home: string, 
/**
 * Other plugins it ships with standalone, by id, found in the plugin dirs.
 */
bundle: Array<string>, };
