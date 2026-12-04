import { definePlugin, feature, t, ui } from "@rookery/sdk"

export default definePlugin({
  features: [
    feature("banner", {
      label: "Greeting banner",
      description: "Shows a greeting banner on the host.",
      hostTypes: ["nest", "workstation"],
      tasks: "tasks/banner.yml",
      config: t.struct({
        enabled: ui(t.bool, {
          label: "Enabled",
          help: "Whether the greeting banner is shown.",
          default: true,
        }),
        greeting: ui(t.string, {
          label: "Greeting",
          help: "Text shown on the banner.",
          default: "Hello",
        }),
      }),
    }),
  ],
})
