import { definePlugin, feature, t, ui } from "@rookery/sdk"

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

// The programs the applications feature installs by default.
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

export default definePlugin({
  features: [
    feature("desktop", {
      label: "Shared desktop",
      description:
        "One XFCE session on display :1 runs as the agent, in TigerVNC on 127.0.0.1:5901, with noVNC beside it on 127.0.0.1:6080. The console's Remote desktop tab draws it through the hub, with the clipboard, and can resize it to the viewer. Programs it starts get the display, the D-Bus session and an unlocked keyring, so none waits on a dialog nobody sees. Graphics run on the CPU unless software_rendering is off and the host has a GPU.",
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
          help: "Render the desktop's graphics on the CPU (Mesa llvmpipe and lavapipe). Off, it uses the host's GPU when it has one.",
          default: true,
        }),
        geometry: ui(t.string, {
          label: "Size",
          help: "The desktop's size when it starts, as WIDTHxHEIGHT. A viewer may resize it.",
          default: "1600x900",
        }),
      }),
    }),
    feature("remote-desktop", {
      label: "Remote desktop",
      description:
        "An RDP server (xrdp with Xorg) on 127.0.0.1:3389, which people with use on the host reach through the hub with `rookery desktop HOST` and a native RDP client: each login as the agent gets an XFCE session of its own that stays when the client leaves, with the clipboard, resizing and, with audio on, sound. The password is made on the host, kept in the agent's ~/.config/rookery/remote-desktop, and is nothing else's: the agent's account keeps no password.",
      packages: remoteDesktop,
      tasks: "tasks/remote-desktop.yml",
      guide: "templates/remote-desktop.md.j2",
      ports: [{ port: 3389, name: "rdp", label: "Remote desktop (RDP)", protocol: "rdp" }],
      config: t.struct({
        audio: ui(t.bool, {
          label: "Sound",
          help: "Play the session's sound on the client, through PipeWire and pipewire-module-xrdp.",
          default: true,
        }),
      }),
    }),
    feature("toolchains", {
      label: "Toolchains",
      description:
        "Node.js and the toolchains of the chosen categories, for the agent: through mise, pinned by checksum, and Ubuntu's packages. What mise resolved is in /var/lib/rookery/toolchains.json. Chrome comes from Google's apt source, which its package then keeps itself, and starts without its first-run dialogs.",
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
        node_versions: ui(t.list(t.string), {
          label: "Node.js versions",
          help: "The Node.js versions mise installs; the first is the default.",
          default: ["24.18.0", "22"],
        }),
      }),
    }),
    feature("applications", {
      label: "Applications",
      description:
        "LibreOffice, GIMP, Inkscape, Evince, OCR, Pandoc and the command line programs the agent works with; Firefox from Mozilla's apt source; and Python tools for documents and desktop automation in /opt/rookery-tools/venv, with Playwright's Chromium when playwright is on. A program that cannot be installed is named and tried again at the next apply.",
      tasks: "tasks/applications.yml",
      config: t.struct({
        firefox: ui(t.bool, { label: "Firefox", help: "Firefox from Mozilla's apt source.", default: true }),
        playwright: ui(t.bool, {
          label: "Playwright",
          help: "Playwright and its Chromium, for the agent.",
          default: true,
        }),
        programs: ui(t.list(t.string), {
          label: "Programs",
          help: "The programs to install, which replace the default list.",
          default: programs,
        }),
      }),
    }),
  ],
})
