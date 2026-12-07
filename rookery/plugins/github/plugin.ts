import { action, definePlugin, feature } from "@rookery/sdk"

export default definePlugin({
  features: [
    feature("cli", {
      label: "GitHub CLI",
      description: "gh, with git using its login for github.com.",
      recommended: true,
      packages: ["gh"],
      tasks: "tasks/install.yml",
      script: "scripts/gh.sh",
      guide: "guide.md",
      secrets: {
        token: {
          label: "Access token",
          help: "A personal access token or fine-grained token. Signs gh in without the browser.",
        },
      },
      actions: {
        status: action({
          label: "GitHub account",
          help: "Whether gh is signed in for the agent, and as whom.",
          role: "account",
          result: "status",
        }),
        login: action({
          label: "Sign in to GitHub",
          help: "Runs gh auth login as the agent. Open github.com/login/device and enter the code it shows.",
          group: "Sign-In",
          role: "signIn",
          terminal: true,
        }),
      },
    }),
  ],
})
