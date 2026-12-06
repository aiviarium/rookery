import { action, definePlugin, feature, t, ui } from "@rookery/sdk"

export default definePlugin({
  features: [
    feature("server", {
      label: "Incus server",
      description:
        "Incus, set up for Rookery's machines with a bridge and a storage pool. An Incus already set up keeps its pools, networks and trust.",
      hostTypes: ["nest"],
      recommended: true,
      tasks: "tasks/server.yml",
      script: "scripts/incus.sh",
      units: ["incus"],
      config: t.struct({
        virtual_machines: ui(t.bool, {
          label: "Virtual machines",
          help: "Installs QEMU, for virtual machines as well as containers.",
          default: true,
        }),
        pool: ui(t.string, {
          label: "Storage pool",
          default: "default",
        }),
        pool_driver: ui(t.string, {
          label: "Pool driver",
          help: "A pool is never made on a disk.",
          default: "dir",
          choices: ["dir", "btrfs", "zfs", "lvm"],
        }),
        pool_source: t.optional(
          ui(t.string, {
            label: "Pool source",
            help: "An existing directory, btrfs file system, ZFS pool or LVM volume group. Never a disk.",
          }),
        ),
        bridge: ui(t.string, { label: "Bridge", default: "incusbr0" }),
        bridge_address: ui(t.string, {
          label: "Bridge address",
          help: "Address and prefix.",
          default: "10.77.0.1/24",
        }),
      }),
      offers: [
        {
          type: "vm",
          label: "Incus virtual machine",
          description: "A KVM guest. The nest needs KVM.",
        },
        {
          type: "container",
          label: "Incus container",
          description: "A system container, with nesting on.",
        },
      ],
      actions: {
        status: action({
          label: "Incus server",
          help: "Incus's version, storage pools and instances.",
          account: "root",
          role: "status",
          result: "status",
        }),
      },
    }),
  ],
})
