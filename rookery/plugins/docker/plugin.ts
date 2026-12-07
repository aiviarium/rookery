import { action, definePlugin, feature, t, ui } from "@rookery/sdk"

export default definePlugin({
  features: [
    feature("engine", {
      label: "Docker engine",
      description:
        "The Docker engine and Compose, for Rookery's services, and for its machines on a nest. An engine already installed is kept as it is.",
      hostTypes: ["nest", "managed", "workstation"],
      tasks: "tasks/engine.yml",
      script: "scripts/docker.sh",
      units: ["docker"],
      config: t.struct({
        sysbox: ui(t.bool, {
          label: "Sysbox",
          help: "For containers that run systemd and Docker themselves.",
          default: false,
        }),
        image: ui(t.string, {
          label: "Machine image",
          help: "The image a new machine starts from.",
          default: "rookery-machine:latest",
        }),
        network: ui(t.string, {
          label: "Machine network",
          help: "The Docker network a new machine joins. It is made if it is missing.",
          default: "rookery",
        }),
        cpus: ui(t.int, {
          label: "Machine CPUs",
          help: "How many CPUs a new machine may use. 0 sets no limit.",
          default: 0,
        }),
        memory: ui(t.string, {
          label: "Machine memory",
          help: "How much memory a new machine may use, such as 4GiB. Empty sets no limit.",
          default: "",
        }),
      }),
      offers: [
        {
          type: "container",
          label: "Docker container",
          description: "An Ubuntu container with systemd. It joins as a host.",
        },
      ],
      actions: {
        status: action({
          label: "Docker engine",
          help: "The engine's version, runtimes and containers.",
          account: "root",
          role: "status",
          result: "status",
        }),
      },
    }),
  ],
})
