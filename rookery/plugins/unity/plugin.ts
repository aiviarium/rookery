import { action, definePlugin, feature, t, ui } from "@rookery/sdk"

export default definePlugin({
  features: [
    feature("cli", {
      label: "Unity CLI",
      description:
        "The Unity CLI with its agent skills, and the libraries the editor needs.",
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
          help: 'Whether the Unity CLI is signed in, and which license is active.',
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
    feature("editor", {
      label: "Unity Editor",
      description:
        "A Unity editor in ~/Unity/Hub/Editor/. Several gigabytes.",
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
