import { action, definePlugin, feature, t, ui } from "@rookery/sdk"

export default definePlugin({
  features: [
    feature("storage", {
      label: "Storage",
      description:
        "What fills the disk, and a cleanup that runs as root, so it works when the agent is over its quota. Features that own caches add their own places to the report and the cleanup.",
      hostTypes: ["managed", "nest", "workstation"],
      recommended: true,
      tasks: "tasks/storage.yml",
      script: "scripts/storage.sh",
      actions: {
        storage: action({
          label: "Storage",
          help: "How much room the agent's folders, the journal, the package cache, temporary files, the largest build and dependency folders and each feature's caches take.",
          account: "root",
          role: "status",
          result: "status",
        }),
        cleanup: action({
          label: "Clean up",
          help: "Empties the package cache, trims the journal to 7 days, removes temporary files older than 3 days that nothing holds, and clears each feature's caches. Projects and volumes stay.",
          account: "root",
          job: true,
          confirm: "Clean up caches and old temporary files on this host?",
          input: t.struct({
            targets: ui(t.bool, {
              label: "Build folders",
              help: "Also delete target folders that cargo marked as cache.",
              default: false,
            }),
          }),
        }),
      },
    }),
    feature("physical", {
      label: "Physical machine",
      description:
        "Firmware, smartmontools and nvme-cli for a host on its own hardware. On a laptop the lid only turns the panel off, NetworkManager runs Wi-Fi and XFCE gets power defaults. Does nothing in a VM or container.",
      hostTypes: ["nest", "workstation"],
      tasks: "tasks/physical.yml",
      config: t.struct({
        laptop: ui(t.string, {
          label: "Laptop",
          help: "auto checks the chassis type and for a battery.",
          default: "auto",
          choices: ["auto", "yes", "no"],
        }),
        lid_suspends_on_battery: ui(t.bool, {
          label: "Suspend on battery",
          help: "On battery, closing the lid suspends.",
          default: false,
        }),
        login: ui(t.bool, {
          label: "Graphical login",
          help: "LightDM and XFCE on a workstation's own screen.",
          default: true,
        }),
      }),
    }),
    feature("cockpit", {
      label: "Cockpit",
      description:
        "A web console for services, storage, packages and files, on port 9090 over the mesh. Log in with a password set on the host.",
      hostTypes: ["nest", "workstation"],
      tasks: "tasks/cockpit.yml",
      units: ["cockpit.socket"],
      config: t.struct({
        packages: ui(t.list(t.string), {
          label: "Packages",
          help: "Ones this Ubuntu lacks are skipped.",
          default: ["cockpit", "cockpit-storaged", "cockpit-packagekit", "cockpit-files"],
        }),
      }),
    }),
  ],
})
