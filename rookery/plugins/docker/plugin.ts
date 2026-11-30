import { action, definePlugin, feature, t, ui } from "@rookery/sdk"

export default definePlugin({
  features: [
    feature("engine", {
      label: "Docker engine",
      description:
        "Install the Docker engine and Compose, with Sysbox beside them when sysbox is on. An engine that is installed already is kept as it is. The host can then run Rookery's services. On a nest, the apply also offers the provisioner docker/container, which its rookeryd serves over Docker's local socket.",
      hostTypes: ["nest", "managed", "workstation"],
      tasks: "tasks/engine.yml",
      script: "scripts/docker.sh",
      units: ["docker"],
      config: t.struct({
        sysbox: ui(t.bool, {
          label: "Sysbox",
          help: "Install Sysbox beside Docker, for containers that run systemd and Docker themselves.",
          default: false,
        }),
      }),
      offers: [
        {
          type: "container",
          label: "Docker container",
          description:
            "An Ubuntu container with systemd on the nest's Docker engine. It joins the mesh as a host and is applied with its profile.",
        },
      ],
      actions: {
        status: action({
          label: "Docker",
          help: "The version of the Docker engine, its runtimes and its containers. Part of Status.",
          account: "root",
          extends: ["status"],
        }),
      },
    }),
  ],
})
