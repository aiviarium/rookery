
/**
 * A titled group of fields on the record page.
 */
export type DisplaySection = { 
/**
 * The name a part override addresses the section by (`rookery.views.section`); the title in lower case when
 * missing.
 */
id?: string, 
/**
 * The heading; a section without one has none.
 */
title?: string, fields: Array<string>, };
