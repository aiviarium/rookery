import { action, definePlugin, feature, t, ui } from "@rookery/sdk"

export default definePlugin({
  features: [
    feature("server", {
      label: "Incus server",
      description:
        "Install Incus on a node and set it up for Rookery's machines: the bridge incusbr0 for the guests and a storage pool in a directory. An Incus that is set up already keeps its pools, networks and trust. After the apply the node offers the provisioners incus/container and incus/vm, which its rookeryd serves over Incus's local socket.",
      hostTypes: ["node"],
      tasks: "tasks/server.yml",
      script: "scripts/incus.sh",
      units: ["incus"],
      config: t.struct({
        virtual_machines: ui(t.bool, {
          label: "Virtual machines",
          help: "Install QEMU, so the node can run virtual machines as well as containers.",
          default: true,
        }),
        pool: ui(t.string, {
          label: "Storage pool",
          help: "The storage pool guests go in.",
          default: "default",
        }),
        pool_driver: ui(t.string, {
          label: "Pool driver",
          help: "The storage pool's driver. A pool is never made on a disk.",
          default: "dir",
          choices: ["dir", "btrfs", "zfs", "lvm"],
        }),
        pool_source: t.optional(
          ui(t.string, {
            label: "Pool source",
            help: "An existing directory, btrfs file system, ZFS pool or LVM volume group, never a disk.",
          }),
        ),
        bridge: ui(t.string, { label: "Bridge", help: "The bridge guests are on.", default: "incusbr0" }),
        bridge_address: ui(t.string, {
          label: "Bridge address",
          help: "The bridge's address and prefix.",
          default: "10.77.0.1/24",
        }),
      }),
      offers: [
        {
          type: "vm",
          label: "Incus virtual machine",
          description:
            "A KVM guest on the node's Incus. The node needs KVM. It joins the mesh as a host and is applied with its profile.",
        },
        {
          type: "container",
          label: "Incus container",
          description:
            "A system container on the node's Incus, with nesting on so its systemd comes up. It joins the mesh as a host and is applied with its profile.",
        },
      ],
      actions: {
        status: action({
          label: "Incus",
          help: "The version of Incus, its storage pools and its instances. Part of Status.",
          account: "root",
          extends: ["status"],
        }),
      },
    }),
  ],
})
