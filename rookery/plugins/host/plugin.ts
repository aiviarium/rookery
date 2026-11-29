import { definePlugin, feature, t, ui } from "@rookery/sdk"

export default definePlugin({
  features: [
    feature("physical", {
      label: "Physical machine",
      description:
        "For a host on its own hardware: firmware, smartmontools and nvme-cli. On a laptop, found from the chassis type or a battery, or as laptop says, the lid keeps the machine running and only switches the panel off, NetworkManager runs Wi-Fi, and XFCE gets power defaults. A workstation also gets a graphical login for its operator (LightDM and XFCE, no autologin). In a virtual machine or a container it changes nothing.",
      hostTypes: ["nest", "workstation"],
      tasks: "tasks/physical.yml",
      config: t.struct({
        laptop: ui(t.string, {
          label: "Laptop",
          help: "Whether the machine is a laptop: auto finds out from the chassis type or a battery.",
          default: "auto",
          choices: ["auto", "yes", "no"],
        }),
        lid_suspends_on_battery: ui(t.bool, {
          label: "Suspend on battery",
          help: "A laptop on battery suspends when its lid closes. Off, it keeps running with the lid closed.",
          default: false,
        }),
        login: ui(t.bool, {
          label: "Graphical login",
          help: "A workstation's operator logs in on the machine's own screen, with LightDM and XFCE.",
          default: true,
        }),
      }),
    }),
    feature("cockpit", {
      label: "Cockpit",
      description:
        "Cockpit, the web console for the machine's services, storage, packages and files, on port 9090 over the mesh. The operator logs in with a password set on the host.",
      hostTypes: ["nest", "workstation"],
      tasks: "tasks/cockpit.yml",
      units: ["cockpit.socket"],
      config: t.struct({
        packages: ui(t.list(t.string), {
          label: "Packages",
          help: "Cockpit's packages. One that this Ubuntu does not have is named and skipped.",
          default: ["cockpit", "cockpit-storaged", "cockpit-packagekit", "cockpit-files"],
        }),
      }),
    }),
  ],
})
