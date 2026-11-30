// What each host type means, in one line, wherever a type is chosen: the profile, adding a host, making a machine.

import type { HostType } from "../api"

export const HOST_TYPE_LABEL: Record<HostType, string> = {
  workstation: "Workstation",
  managed: "Managed",
  nest: "Nest",
}

export const HOST_TYPE_TEXT: Record<HostType, string> = {
  workstation: "Applies its whole profile: tools, desktop, settings",
  managed: "Rookery reaches it (terminal, files, logs) but changes nothing on it",
  nest: "Hosts machines: Incus or Docker run here and Rookery makes machines on it",
}

/** The types in the order they are offered. */
export const HOST_TYPES: HostType[] = ["workstation", "managed", "nest"]

/** The provisioners whose machines can host machines of their own: a VM has its own kernel, a container does not. */
export const NESTING_PROVISIONERS = new Set(["incus/vm"])
