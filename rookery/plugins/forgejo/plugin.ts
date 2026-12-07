import { action, definePlugin, feature, t, ui } from "@rookery/sdk"

export default definePlugin({
  features: [
    feature("cli", {
      label: "Forgejo and Gitea CLI",
      description: "tea, for Forgejo and Gitea servers such as Codeberg.",
      recommended: false,
      tasks: "tasks/install.yml",
      script: "scripts/tea.sh",
      guide: "guide.md",
      config: t.struct({
        url: ui(t.string, {
          label: "Server address",
          help: "Your Forgejo or Gitea server's address.",
          default: "https://codeberg.org",
        }),
      }),
      secrets: {
        token: {
          label: "Access token",
          help: "An access token with repository read and write. Signs tea in.",
        },
      },
      actions: {
        status: action({
          label: "Forgejo account",
          help: "Whether tea is signed in for the agent, and to which server.",
          role: "account",
          result: "status",
        }),
        login: action({
          label: "Sign in to Forgejo",
          help: "Runs tea login add as the agent for the feature's server. It asks for an access token.",
          group: "Sign-In",
          role: "signIn",
          terminal: true,
        }),
      },
    }),
  ],
})
