import { definePlugin, feature, packages, t, ui } from "@rookery/sdk"

// The packages of the shared desktop.
const desktop = [
  "dbus-user-session",
  "dbus-x11",
  "xfce4",
  "xfce4-terminal",
  "tigervnc-standalone-server",
  "tigervnc-tools",
  "novnc",
  "websockify",
  "xauth",
  "x11-utils",
  "x11-xserver-utils",
  "xdotool",
  "wmctrl",
  "xclip",
  "scrot",
  "at-spi2-core",
  "python3-pyatspi",
  "xdg-utils",
  "xdg-user-dirs",
  "xdg-desktop-portal-gtk",
  "gnome-keyring",
  "libsecret-tools",
  "libgl1-mesa-dri",
  "libgl1",
  "libglu1-mesa",
  "libegl1",
  "libgbm1",
  "libvulkan1",
  "mesa-vulkan-drivers",
  "mesa-utils",
  "vulkan-tools",
  "xvfb",
  "imagemagick",
  "fonts-dejavu",
  "pipewire",
  "pipewire-pulse",
  "wireplumber",
  "pulseaudio-utils",
  "ffmpeg",
]

// The packages of the remote desktop: xrdp with its Xorg back end, XFCE, and
// pam_pwdfile, which keeps its password apart from the agent's account.
const remoteDesktop = [
  "xrdp",
  "xorgxrdp",
  "libpam-pwdfile",
  "dbus-x11",
  "xfce4",
  "xfce4-terminal",
  "xauth",
  "xclip",
  "xdg-utils",
  "openssl",
  "fonts-dejavu",
]

// The Ubuntu programs the applications feature installs by default.
const programs = [
  "mousepad",
  "thunar-archive-plugin",
  "xarchiver",
  "xsel",
  "at-spi2-core",
  "libreoffice-writer",
  "libreoffice-calc",
  "libreoffice-impress",
  "libreoffice-draw",
  "evince",
  "gimp",
  "inkscape",
  "ristretto",
  "ffmpeg",
  "poppler-utils",
  "tesseract-ocr",
  "tesseract-ocr-eng",
  "tesseract-ocr-deu",
  "ocrmypdf",
  "pandoc",
  "fonts-liberation",
  "fonts-noto-core",
  "fonts-noto-cjk",
  "fonts-noto-color-emoji",
  "bash-completion",
  "tmux",
  "git-lfs",
  "fzf",
  "tree",
  "less",
  "file",
  "7zip",
  "cmake",
  "ninja-build",
  "python3-tk",
  "pipx",
  "htop",
  "ncdu",
  "lsof",
  "strace",
  "pciutils",
  "usbutils",
  "dnsutils",
  "yq",
  "restic",
  "libssl-dev",
  "nodejs",
  "npm",
]

// What the applications feature installs unless a profile removes it.
const applicationDefaults = [
  ...programs.map((name) => `apt:${name}`),
  "recipe:workstation/firefox",
  "recipe:workstation/playwright",
]

/** Carries an applications feature's config from before the package selection to it. */
export const migrate = (feature: string, from: string, config: Record<string, unknown>) => {
  if (feature !== "applications") return config
  // Every 0.x version before 0.12.0 said the programs and the browsers as fields of their own.
  if (from !== "" && !/^0\.(?:[0-9]|1[01])\./.test(from)) return config
  if (!("programs" in config || "firefox" in config || "playwright" in config)) return config
  const aptDefaults = programs.map((name) => `apt:${name}`)
  const chosen = Array.isArray(config.programs)
    ? config.programs.filter((name): name is string => typeof name === "string")
    : programs
  const add = chosen.map((name) => `apt:${name}`).filter((id) => !aptDefaults.includes(id))
  const remove = aptDefaults.filter((id) => !chosen.includes(id.slice("apt:".length)))
  if (config.firefox === false) remove.push("recipe:workstation/firefox")
  if (config.playwright === false) remove.push("recipe:workstation/playwright")
  const rest = { ...config }
  delete rest.programs
  delete rest.firefox
  delete rest.playwright
  return { ...rest, packages: { add, remove } }
}

export default definePlugin({
  catalogue: "catalogue.json",
  features: [
    feature("desktop", {
      label: "Shared desktop",
      description:
        "An XFCE session as the agent, in TigerVNC with noVNC, which the Remote desktop tab shows.",
      recommended: true,
      packages: desktop,
      tasks: "tasks/desktop.yml",
      guide: "templates/desktop.md.j2",
      ports: [
        { port: 5901, name: "vnc", label: "Shared desktop (VNC)", protocol: "vnc" },
        { port: 6080, name: "novnc", label: "Shared desktop in a browser (noVNC)", protocol: "http" },
      ],
      config: t.struct({
        software_rendering: ui(t.bool, {
          label: "CPU rendering",
          help: "Force CPU rendering even when the host has a GPU.",
          default: false,
        }),
        geometry: ui(t.string, {
          label: "Size",
          help: "WIDTHxHEIGHT at start. A viewer may resize it.",
          default: "1600x900",
        }),
        render_node: ui(t.string, {
          label: "GPU",
          help: "A render node such as /dev/dri/renderD129, or a PCI address such as 0000:01:00.0; empty picks the discrete GPU.",
          default: "",
        }),
      }),
    }),
    feature("remote-desktop", {
      label: "Remote desktop",
      description:
        "An RDP server for a native client, through `rookery desktop HOST`. Each login gets its own XFCE session. The password is in the agent's ~/.config/rookery/remote-desktop.",
      packages: remoteDesktop,
      tasks: "tasks/remote-desktop.yml",
      guide: "templates/remote-desktop.md.j2",
      ports: [{ port: 3389, name: "rdp", label: "Remote desktop (RDP)", protocol: "rdp" }],
      config: t.struct({
        audio: ui(t.bool, {
          label: "Sound",
          help: "Plays the session's sound on the client.",
          default: true,
        }),
      }),
    }),
    feature("toolchains", {
      label: "Toolchains",
      description: "Node.js and the chosen toolchains for the agent, through mise and Ubuntu's packages.",
      recommended: true,
      tasks: "tasks/toolchains.yml",
      config: t.struct({
        web: ui(t.bool, { label: "Web", help: "Bun, Deno and pnpm.", default: true }),
        native: ui(t.bool, { label: "Native", help: "Rust, Clang and Go.", default: true }),
        jvm: ui(t.bool, {
          label: "JVM",
          help: "OpenJDK 21, Maven, Gradle, Kotlin, Scala and sbt.",
          default: true,
        }),
        dotnet: ui(t.bool, { label: ".NET", help: "The .NET SDK.", default: true }),
        scripting: ui(t.bool, { label: "Scripting", help: "Ruby, PHP, Erlang and Elixir.", default: true }),
        scientific: ui(t.bool, { label: "Scientific", help: "R.", default: true }),
        chrome: ui(t.bool, { label: "Chrome", help: "Google Chrome.", default: true }),
        build_caches: ui(t.bool, {
          label: "Build caches",
          help: "Set up compiler caches and faster linkers for the toolchains it installs.",
          default: true,
        }),
      }),
    }),
    feature("applications", {
      label: "Applications",
      description:
        "LibreOffice, GIMP, Inkscape, OCR, Pandoc, Firefox, command line tools, and Python tools for documents and desktop automation.",
      recommended: true,
      tasks: "tasks/applications.yml",
      config: t.struct({
        packages: packages({
          label: "Packages",
          help: "Add or remove packages; the defaults stay unless removed.",
          sources: ["apt", "npm", "pipx", "recipe"],
          defaults: applicationDefaults,
        }),
      }),
    }),
  ],
})
