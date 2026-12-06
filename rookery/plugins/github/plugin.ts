import { action, definePlugin, feature } from "@rookery/sdk"

export default definePlugin({
  features: [
    feature("cli", {
      label: "GitHub CLI",
      description: "gh, with git using its login for github.com. A GH_TOKEN secret works without signing in.",
      recommended: true,
      packages: ["gh"],
      script: "scripts/gh.sh",
      actions: {
        status: action({
          label: "GitHub account",
          help: "Whether gh is signed in for the agent, and as whom.",
          role: "account",
          result: "status",
        }),
        login: action({
          label: "Sign in to GitHub",
          help: "Runs gh auth login as the agent. Open github.com/login/device and enter the code it shows. A GH_TOKEN secret on the host takes precedence.",
          group: "Sign-In",
          role: "signIn",
          terminal: true,
        }),
      },
    }),
  ],
})
