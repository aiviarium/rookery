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
