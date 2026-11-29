import { action, definePlugin, feature, t, ui } from "@rookery/sdk"

export default definePlugin({
  features: [
    feature("cli", {
      label: "Unity CLI",
      description:
        "Install the Unity CLI with its agent skills, and the libraries the Unity editor needs. Adds the Unity sign-in to the overview, and its state to Status, Self-Test and Update.",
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
          help: 'Whether the Unity CLI is signed in on the host and which license is active. Part of "Show who is signed in".',
          extends: ["sign-in:status"],
        }),
        status: action({
          label: "Unity CLI and editors",
          help: "The version of the Unity CLI and the editors that are installed. Part of Status and of the Self-Test.",
          extends: ["status", "smoke"],
        }),
        update: action({
          label: "Update the Unity CLI",
          help: "Bring the Unity CLI to its latest version. Part of Update.",
          extends: ["update"],
        }),
        login: action({
          label: "Sign in to Unity",
          help: "Runs unity auth login on the host as the agent and shows its link here. Open the link in your own browser and sign in; the host notices by itself. The license is activated afterwards, falling back to Unity Personal and accepting its terms.",
          group: "Sign-In",
          terminal: true,
        }),
        license: action({
          label: "Activate the Unity license",
          help: "Activate the license of the signed-in account, falling back to Unity Personal and accepting its terms. Needs the sign-in to have been done once.",
          group: "Sign-In",
        }),
      },
    }),
    feature("editor", {
      label: "Unity Editor",
      description:
        "Install a Unity editor with the CLI, several gigabytes, in ~/Unity/Hub/Editor/; unity editors --installed lists it.",
      requires: ["unity/cli"],
      tasks: "tasks/editor.yml",
      config: t.struct({
        editor_version: ui(t.string, {
          label: "Version",
          help: "The editor's version.",
          default: "6000.7.0b8",
        }),
        editor_modules: ui(t.list(t.string), {
          label: "Modules",
          help: "The editor's modules, such as webgl.",
          default: ["webgl"],
        }),
      }),
    }),
  ],
})
