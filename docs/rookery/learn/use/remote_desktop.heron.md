# Remote desktop {#remote_desktop}

A workstation has two desktops you can reach:

- **The shared desktop**, from `workstation/desktop`: the agent's own display, `:1`, an XFCE session in TigerVNC. The console draws it in the host's **Remote desktop** tab. What the agent opens there you see, and the other way round.
- **An RDP session**, from `workstation/remote-desktop`: an XFCE session of its own for each login, for a native RDP client, opened with `rookery desktop`.

Both servers listen on the workstation's loopback only. You reach them through the hub: each connection is a call of the host's `Network.connect`, which the hub lets through for people with `use` on the host.

## The shared desktop in the console {#the_shared_desktop_in_the_console}

Add the feature to the workstation's profile and apply it:

```sh
rookery profile set ws-1 --keep --feature workstation/desktop
rookery apply ws-1
```

Or open the host's **Remote desktop** tab: without the feature it offers **Add it to the profile**, which adds `workstation/desktop` and applies the profile. A managed host takes no features; make it a workstation in its profile first.

Once the apply is done, the tab connects by itself. The viewer is part of the console's module, an RFB (VNC) client from noVNC, and its bytes go over `Network.connect` in the session the console already has with the hub. It needs nothing else of the shell, so it works the same in the Sparrow desktop app, in a browser, or in any other Sparrow shell, with no local port and no program to install.

In the tab:

- **Scale to fit** shrinks the desktop into the tab. **Resize desktop** sets the desktop's own size to the viewer's, and follows when the viewer changes size. **1:1** shows it pixel for pixel, with scroll bars when it is larger. The choice is kept in this browser.
- **Full window** gives the desktop the whole window, with the same controls; **Leave full window** or Esc outside the desktop brings it back. The connection stays.
- Click the desktop to type into it; the tab says whether keys go to it. **Ctrl+Alt+Del** sends that combination, which your own system would otherwise take.
- **Paste** puts your clipboard's text on the desktop's clipboard. Where the shell does not let the console read your clipboard, it asks you to paste the text instead. **Copy** puts what the desktop last copied on yours.
- A dropped connection is tried again a few times by itself. **Disconnect** ends it, **Connect** or **Reconnect** starts it again.

The desktop is shared: everyone viewing it, and the agent, see the same screen, and **Resize desktop** changes its size for all of them. It starts at the feature's `geometry` (1600x900 by default) and stays at the last size it was given until it restarts.

The console reads the VNC password from the agent's `~/.config/tigervnc/password` with the host's `Files.read`; if it cannot, it asks for it. The apply makes the password on the host, and it guards the server against other programs on the host that reach `127.0.0.1:5901`.

## RDP from the command line {#rdp_from_the_command_line}

Add `workstation/remote-desktop` to the profile and apply it:

```sh
rookery profile set ws-1 --keep --feature workstation/remote-desktop
rookery apply ws-1
```

On a new machine, give it to `rookery machine create` with `--feature workstation/remote-desktop`, or pick it in the console. The apply installs xrdp, XFCE and PipeWire's xrdp module from Ubuntu's packages.

Each login as the agent gets an XFCE session of its own that stays when you disconnect and comes back the next time. The clipboard, resizing the window and, with `audio` on (the default), sound work as RDP clients expect.

The apply also makes the password, on the host: 24 random characters in the agent's `~/.config/rookery/remote-desktop`, readable by the agent alone. xrdp checks it through `pam_pwdfile` against a hash only root reads, so the agent's account itself still has no password, and `root` cannot log in over RDP. Rookery hands the password to those with `use` on the host when they connect. To change it, delete the file and apply again.

```sh
rookery desktop ws-1
```

That opens a port on `127.0.0.1`, reads the username and password, and starts your RDP client on it: FreeRDP (`sdl-freerdp3`, `xfreerdp3` or `xfreerdp`) or Remmina on Linux, Windows App on macOS (the password goes to the clipboard), `mstsc` on Windows (the password goes to the credential manager). The forward ends with the client. Without a client, or with `--print`, it prints the address, the username, the password and a `.rdp` file, and forwards until you stop it.

On Ubuntu, `sudo apt install freerdp3-sdl` gets FreeRDP. On a Mac, install Windows App from the App Store.

The console's Remote desktop tab shows the RDP username and this command when the host has the feature.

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
