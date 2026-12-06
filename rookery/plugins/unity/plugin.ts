import { action, definePlugin, feature, t, ui } from "@rookery/sdk"

export default definePlugin({
  features: [
    feature("cli", {
      label: "Unity CLI",
      description: "The Unity CLI with its agent skills, and the libraries the editor needs.",
      packages: [
        "libgtk-3-0t64",
        "libnss3",
        "libasound2t64",
        "libglu1-mesa",
        "libgbm1",
        "libxtst6",
        "libxss1",
        "cpio",
      ],
      tasks: "tasks/cli.yml",
      script: "scripts/unity.sh",
      guide: "guide.md",
      actions: {
        account: action({
          label: "Unity sign-in and license",
          help: "Whether the Unity CLI is signed in, and which license is active.",
          extends: ["sign-in:status"],
        }),
        status: action({
          label: "Unity CLI and editors",
          help: "The Unity CLI's version and the installed editors.",
          extends: ["status", "smoke"],
        }),
        update: action({
          label: "Update the Unity CLI",
          help: "Updates the Unity CLI to its latest version.",
          extends: ["update"],
        }),
        login: action({
          label: "Sign in to Unity",
          help: "Runs unity auth login as the agent and shows its link. Sign in in your browser. Then activates the license, falling back to Unity Personal and accepting its terms.",
          group: "Sign-In",
          terminal: true,
        }),
        license: action({
          label: "Activate the Unity license",
          help: "Activates the signed-in account's license, falling back to Unity Personal and accepting its terms. Needs a sign-in first.",
          group: "Sign-In",
        }),
      },
    }),
    feature("vcs", {
      label: "Unity Version Control",
      description:
        "Unity Version Control's command line, cm, from Unity's apt repository. Signing in is optional.",
      tasks: "tasks/vcs.yml",
      script: "scripts/vcs.sh",
      guide: "guide.md",
      actions: {
        status: action({
          label: "Unity Version Control",
          help: "The cm version and whether a client configuration exists.",
          extends: ["status"],
        }),
        account: action({
          label: "Unity Version Control sign-in",
          help: "Whether cm is signed in. Signing in is optional.",
          extends: ["sign-in:status"],
        }),
        login: action({
          label: "Sign in to Unity Version Control",
          help: "Runs cm configure as the agent in a terminal, which asks for the server and signs in with your Unity ID. Optional: skip it when the account has no Version Control.",
          group: "Sign-In",
          terminal: true,
        }),
        update: action({
          label: "Update Unity Version Control",
          help: "Updates cm to the latest version from Unity's apt repository.",
          extends: ["update"],
          account: "root",
        }),
      },
    }),
    feature("editor", {
      label: "Unity Editor",
      description: "A Unity editor in ~/Unity/Hub/Editor/. Several gigabytes.",
      requires: ["unity/cli"],
      tasks: "tasks/editor.yml",
      config: t.struct({
        editor_version: ui(t.string, {
          label: "Version",
          default: "6000.7.0b8",
        }),
        editor_modules: ui(t.list(t.string), {
          label: "Modules",
          help: "Such as webgl.",
          default: ["webgl"],
        }),
      }),
    }),
  ],
})
