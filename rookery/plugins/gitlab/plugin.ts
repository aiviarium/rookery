import { action, definePlugin, feature, t, ui } from "@rookery/sdk"

export default definePlugin({
  features: [
    feature("cli", {
      label: "GitLab CLI",
      description: "glab, with git using its login. gitlab.com or a self-managed GitLab.",
      recommended: false,
      tasks: "tasks/install.yml",
      script: "scripts/glab.sh",
      guide: "guide.md",
      config: t.struct({
        host: ui(t.string, {
          label: "GitLab host",
          help: "gitlab.com, or your GitLab's host name.",
          default: "gitlab.com",
        }),
      }),
      secrets: {
        token: {
          label: "Access token",
          help: "A personal access token with api and write_repository. Signs glab in without the browser.",
        },
      },
      actions: {
        status: action({
          label: "GitLab account",
          help: "Whether glab is signed in for the agent, and as whom.",
          role: "account",
          result: "status",
        }),
        login: action({
          label: "Sign in to GitLab",
          help: "Runs glab auth login as the agent for the feature's host. Sign in through your browser or paste a token.",
          group: "Sign-In",
          role: "signIn",
          terminal: true,
        }),
      },
    }),
  ],
})
