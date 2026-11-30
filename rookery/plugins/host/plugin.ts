import { definePlugin, feature, t, ui } from "@rookery/sdk"

export default definePlugin({
  features: [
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
