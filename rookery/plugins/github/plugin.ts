import { action, definePlugin, feature } from "@rookery/sdk"

export default definePlugin({
  features: [
    feature("cli", {
      label: "GitHub CLI",
      description:
        "GitHub's command line tool, gh, and git set up to use its login for github.com. Adds its sign-in to the overview. A GH_TOKEN secret given to the host works without signing in.",
      packages: ["gh"],
      script: "scripts/gh.sh",
      actions: {
        status: action({
          label: "GitHub sign-in",
          help: 'Whether gh is signed in for the agent account, and as whom. Part of "Show who is signed in".',
          extends: ["sign-in:status"],
        }),
        login: action({
          label: "Sign in to GitHub",
          help: "Runs gh auth login on the host as the agent, without a token. It shows a one-time code and the address github.com/login/device: open it in your own browser and enter the code. git then uses that login for github.com over HTTPS. A GH_TOKEN secret given to this host takes precedence over it.",
          group: "Sign-In",
          terminal: true,
        }),
      },
    }),
  ],
})
