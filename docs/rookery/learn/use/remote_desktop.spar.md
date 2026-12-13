# Remote desktop {#remote_desktop}

A workstation has two desktops you can reach:

- **The shared desktop**, from `workstation/desktop`: the agent's own display, `:1`, an XFCE session in TigerVNC, for a VNC client. What the agent opens there you see, and the other way round.
- **An RDP session**, from `workstation/remote-desktop`: an XFCE session of its own for each login, for a native RDP client, opened with `rookery desktop`.

Both servers listen on the workstation's loopback only. You reach them through the hub: each connection is a call of the host's `Network.connect`, which the hub lets through for people with `use` on the host.

## The shared desktop {#the_shared_desktop}

Add the feature to the workstation's profile and apply it:

```sh
rookery profile set ws-1 --keep --feature workstation/desktop
rookery apply ws-1
```

Then forward its VNC port to your machine and open it in any VNC client:

```sh
rookery forward ws-1 5901
```

The desktop is shared: everyone viewing it, and the agent, see the same screen. It starts at the feature's `geometry` (1600x900 by default). The VNC password is in the agent's `~/.config/tigervnc/password` on the host, which `rookery file` reads; the apply makes it, and it guards the server against other programs on the host that reach `127.0.0.1:5901`.

## In a Sparrow client {#in_a_client}

A host's facet brings a desktop and a terminal that a Sparrow client can draw in a frame. Open the host's **Desktop** or **Terminal** view in a client that runs the code a facet brings, and approve the code when it asks. A client that doesn't run it shows the host's ports or its terminals as a list instead.

The desktop view is noVNC. It scales to the frame and takes the client's colours. The clipboard goes both ways. It reads the VNC password from the agent's home, so you don't type it. If the connection drops, **Connect again** reconnects. A host without `workstation/desktop` says so.

The terminal view is xterm.js. It joins the terminal that runs on the host, or opens one as the agent. It follows the size of its frame and the client's colours. When the program ends, it offers a new terminal.

## In VS Code {#in_vscode}

The hub's facet `rookery.hosts` brings a module for VS Code. Connect VS Code to the hub with the Sparrow extension and approve the module. A **Rookery hosts** item then shows in the status bar, with the number of ports it forwards. It opens a menu with these commands:

- **Terminal** opens a terminal of a host in the terminal panel, a new one or one that runs. Closing the panel leaves the terminal running on the host.
- **Forward a port** lists the host's declared ports and opens one on `127.0.0.1`. For a web port, the module offers to open it in the browser.
- **Forwarded ports** lists them and stops one.
- **Desktop** opens the host's desktop view.
- **Add the host's home to the workspace** shows the agent's files in the explorer as `sparrow://HUB/host.ID.files/PATH`, and you edit them in place.

The command ids are `rookery.host.terminal`, `rookery.host.forward`, `rookery.host.forwards`, `rookery.host.desktop` and `rookery.host.addFolder`, and `rookery.host.menu` for the status bar item.

The files of a host follow the rules of its `Files` service: they stay inside the host's roots.

## Theia IDE on a workstation {#theia_ide}

Add **Theia IDE** to the workstation's profile and apply it. The first apply builds the IDE. It runs under the agent's account, including terminals, Git, extensions and language servers. You can use it without a desktop.

```sh
rookery profile set ws-1 --keep --feature workstation/ide
rookery apply ws-1
rookery forward ws-1 ide
```

Open the address the forward prints. In VS Code you can also choose **Forward a port**, **3100 (Theia IDE)** and **Open in browser**. In the host's **Files** view, open `.config/rookery/ide-token` under the agent's home. Copy the token into the sign-in form.

On Linux with Wayland and the default agent account, you can copy the token straight to your clipboard with `rookery file get ws-1 /home/agent/.config/rookery/ide-token - | wl-copy`.

The **Workspace folder** setting chooses the folder to open under the agent's home. Its default is `workspace`. To connect the IDE to a hub, set **Sparrow hub** to an origin such as `https://hub.example.com`. Keep credentials out of this setting.

## RDP from the command line {#rdp_from_the_command_line}

Add `workstation/remote-desktop` to the profile and apply it:

```sh
rookery profile set ws-1 --keep --feature workstation/remote-desktop
rookery apply ws-1
```

On a new machine, give it to `rookery machine create` with `--feature workstation/remote-desktop`. The apply installs xrdp, XFCE and PipeWire's xrdp module from Ubuntu's packages.

Each login as the agent gets an XFCE session of its own that stays when you disconnect and comes back the next time. The clipboard, resizing the window and, with `audio` on (the default), sound work as RDP clients expect.

The apply also makes the password, on the host: 24 random characters in the agent's `~/.config/rookery/remote-desktop`, readable by the agent alone. xrdp checks it through `pam_pwdfile` against a hash only root reads, so the agent's account itself still has no password, and `root` cannot log in over RDP. Rookery hands the password to those with `use` on the host when they connect. To change it, delete the file and apply again.

```sh
rookery desktop ws-1
```

That opens a port on `127.0.0.1`, reads the username and password, and starts your RDP client on it: FreeRDP (`sdl-freerdp3`, `xfreerdp3` or `xfreerdp`) or Remmina on Linux, Windows App on macOS (the password goes to the clipboard), `mstsc` on Windows (the password goes to the credential manager). The forward ends with the client. Without a client, or with `--print`, it prints the address, the username, the password and a `.rdp` file, and forwards until you stop it.

On Ubuntu, `sudo apt install freerdp3-sdl` gets FreeRDP. On a Mac, install Windows App from the App Store.


## Any port from the command line {#any_port_from_the_command_line}

`rookery forward HOST PORT` forwards any port a feature declares to your machine, without a client; `rookery forward HOST` lists them, and so does the **Ports** list at the bottom of the Remote desktop tab. For the shared desktop:

```sh
rookery forward ws-1 vnc       # for a VNC client
rookery forward ws-1 novnc     # noVNC's own page; open the address it prints
```

## What is checked {#what_is_checked}

- The hub lets `Network.connect` through for people with `use` on the host, and for nobody else.
- rookeryd connects only to ports a feature of the host's last good apply declares, on `127.0.0.1`. `Network.ports` lists them.
- TigerVNC asks for its password and xrdp for its own, so a program on the host that reaches the loopback still cannot log in without them.
