
/**
 * `notify.setPref`: mute a kind, or hear it again, and whether it comes as a native notification.
 */
export type NotifyPref = { kind: string, muted: boolean, 
/**
 * Whether the person wants this kind natively. Left out, it stays as it is.
 */
native?: boolean, };
