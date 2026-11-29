import { action, definePlugin, feature, t, ui } from "@rookery/sdk"

export default definePlugin({
  features: [
    feature("restic", {
      label: "Backups",
      description:
        "Nightly encrypted snapshots of the agent's home and workspaces with restic, stored through rclone. Set the repository, for example rclone:b2:my-bucket/laptop, and send two file secrets to the host: the repository password as ~/.config/rookery-backup/password and the rclone configuration as ~/.config/rclone/rclone.conf. Caches, downloaded dependencies and build output are left out.",
      packages: ["restic", "rclone"],
      tasks: "tasks/install.yml",
      script: "scripts/backup.sh",
      guide: "guide.md",
      config: t.struct({
        repository: ui(t.string, {
          label: "Repository",
          help: "Where snapshots go, as restic names it, such as rclone:b2:my-bucket/laptop. Empty: no snapshots are taken.",
          default: "",
        }),
        system_paths: ui(t.list(t.string), {
          label: "System paths",
          help: "Paths outside the agent's home and /srv/agent that snapshots hold.",
          default: ["/etc/rookery", "/var/lib/rookery"],
        }),
        exclude: ui(t.list(t.string), {
          label: "Left out",
          help: "Patterns of what snapshots leave out, as restic reads them.",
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
          label: "Daily snapshots",
          help: "How many daily snapshots to keep.",
          default: 7,
        }),
        keep_weekly: ui(t.int, {
          label: "Weekly snapshots",
          help: "How many weekly snapshots to keep.",
          default: 4,
        }),
        keep_monthly: ui(t.int, {
          label: "Monthly snapshots",
          help: "How many monthly snapshots to keep.",
          default: 6,
        }),
      }),
      actions: {
        snapshot: action({
          label: "Back up now",
          help: "Take a snapshot now and apply the retention policy. The first run creates the repository.",
          account: "root",
        }),
        list: action({
          label: "List snapshots",
          help: "The snapshots in the repository, of this host and of others that share it.",
          account: "root",
        }),
        ids: action({
          label: "Snapshot ids",
          help: "The ids of the snapshots, newest first.",
          account: "root",
        }),
        restore: action({
          label: "Restore a snapshot",
          help: "Put the files of a snapshot back where they were taken from, on this host or on a freshly set-up one that was given the same repository and secrets. Files that are not in the snapshot stay as they are.",
          account: "root",
          confirm: "Restore the snapshot over the files of this host?",
          input: t.struct({
            snapshot: ui(t.string, { label: "Snapshot", default: "latest", choices: "ids" }),
          }),
        }),
        last: action({
          label: "Last snapshot",
          help: "When the last snapshot was taken and when the next one is due. Part of Status.",
          account: "root",
          extends: ["status"],
        }),
      },
    }),
  ],
})
