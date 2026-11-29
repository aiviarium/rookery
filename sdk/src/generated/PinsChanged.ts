
/**
 * The event `pins.changed`, to the user's windows (a personal pin) or the space's members (a shared one):
 * ask `pins.list` again.
 */
export type PinsChanged = { spaceId: string | null, };
