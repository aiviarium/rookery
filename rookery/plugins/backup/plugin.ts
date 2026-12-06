import { action, definePlugin, feature, t, ui } from "@rookery/sdk"

export default definePlugin({
  features: [
    feature("restic", {
      label: "Backups",
      description:
        "Nightly encrypted restic snapshots of the agent's home and workspaces, stored through rclone. Set the repository password and the rclone configuration here: they are sealed and written to the host as files.",
      packages: ["restic", "rclone"],
      tasks: "tasks/install.yml",
      script: "scripts/backup.sh",
      guide: "guide.md",
      config: t.struct({
        repository: ui(t.string, {
          label: "Repository",
          help: "Such as rclone:b2:my-bucket/laptop. Empty takes no snapshots.",
          default: "",
        }),
        password: ui(t.string, {
          label: "Repository password",
          help: "restic's repository password. Sealed, and written to the host as ~/.config/rookery-backup/password. Empty keeps the file the host has.",
          secret: true,
          default: "",
        }),
        rclone_config: ui(t.string, {
          label: "rclone configuration",
          help: "The contents of rclone.conf for the repository's remote. Sealed, and written to the host as ~/.config/rclone/rclone.conf. Empty keeps the file the host has.",
          secret: true,
          default: "",
        }),
        system_paths: ui(t.list(t.string), {
          label: "System paths",
          help: "Paths outside the agent's home and /srv/agent to include.",
          default: ["/etc/rookery", "/var/lib/rookery"],
        }),
        exclude: ui(t.list(t.string), {
          label: "Left out",
          help: "restic exclude patterns.",
          default: [
            "**/.cache",
            "**/node_modules",
            "**/.npm/_cacache",
            "**/.cargo/registry",
            "**/target/debug",
            "**/target/release",
            "**/.gradle/caches",
            "~/.local/share/Trash",
            "~/.local/share/mise/installs",
          ],
        }),
        keep_daily: ui(t.int, {
          label: "Daily snapshots kept",
          default: 7,
        }),
        keep_weekly: ui(t.int, {
          label: "Weekly snapshots kept",
          default: 4,
        }),
        keep_monthly: ui(t.int, {
          label: "Monthly snapshots kept",
          default: 6,
        }),
      }),
      actions: {
        snapshot: action({
          label: "Back up now",
          help: "Takes a snapshot and prunes old ones. The first run creates the repository.",
          account: "root",
          job: true,
        }),
        list: action({
          label: "List snapshots",
          help: "Snapshots in the repository, from every host that shares it.",
          account: "root",
          result: "table",
        }),
        ids: action({
          label: "Snapshot ids",
          help: "Newest first.",
          account: "root",
          hidden: true,
        }),
        restore: action({
          label: "Restore a snapshot",
          help: "Puts a snapshot's files back where they were taken. Files not in the snapshot stay as they are.",
          account: "root",
          job: true,
          confirm: "Restore the snapshot over the files of this host?",
          input: t.struct({
            snapshot: ui(t.string, { label: "Snapshot", default: "latest", choices: "ids" }),
          }),
        }),
        last: action({
          label: "Backups",
          help: "When the last snapshot was taken and the next is due.",
          account: "root",
          role: "status",
          result: "status",
        }),
      },
    }),
  ],
})
