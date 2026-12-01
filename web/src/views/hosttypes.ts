// The host types and their labels, wherever a type is chosen: the profile, adding a host, making a machine.

import type { HostType } from "../api"

export const HOST_TYPE_LABEL: Record<HostType, string> = {
  workstation: "Workstation",
  managed: "Managed",
  nest: "Nest",
}

/** The types in the order they are offered. */
export const HOST_TYPES: HostType[] = ["workstation", "managed", "nest"]

/** The provisioners whose machines can host machines of their own: a VM has its own kernel, a container does not. */
export const NESTING_PROVISIONERS = new Set(["incus/vm"])
