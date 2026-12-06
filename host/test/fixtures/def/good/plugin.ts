import { action, definePlugin, feature, t, ui } from "@rookery/sdk"

export default definePlugin({
  features: [
    feature("engine", {
      label: "Engine",
      hostTypes: ["nest"],
      tasks: "tasks/engine.yml",
      script: "scripts/engine.sh",
      config: t.struct({ sysbox: ui(t.bool, { label: "Sysbox", default: false }) }),
      offers: [{ type: "box", label: "A box" }],
      actions: {
        status: action({ label: "Status", account: "root", role: "status", result: "status" }),
        login: action({
          label: "Sign in",
          terminal: true,
          input: t.struct({ name: ui(t.string, { label: "Name" }) }),
        }),
      },
    }),
  ],
})

export function migrate(_feature: string, _from: string, config: Record<string, unknown>) {
  return { ...config, sysbox: config.sysbox === "yes" }
}
