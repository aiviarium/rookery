# Existing machine over SSH {#ssh}

`rookery host add` is for a machine you can already log in to over SSH, such as a server at a provider or a VM. It uses SSH once, to put Rookery on the machine. After that the host dials in to the hub and SSH is no longer used.

## Enrol it {#enrol_it}

```bash
rookery host add build-1 root@203.0.113.30 --type nest --feature docker/engine
rookery apply build-1
```

What happens:

1. Rookery logs in with its own key from `~/.config/rookery/ssh/`, your SSH agent's keys or `--key FILE`. `--password-stdin` takes a password for this one login.
2. It records the machine's host key in `~/.config/rookery/ssh/known_hosts` and refuses a changed one later.
3. It installs its own public key for break-glass.
4. It copies this `rookery` program to the machine, as `/usr/local/bin/rookery`.
5. It runs `rookery host join` there, with a one-time invite on standard input. The invite never shows in a process list. When the user isn't root, it runs it with `sudo -n`.
6. The machine starts `rookeryd`, and appears in `rookery host list`.

The program you run must be Linux for the machine's architecture. From macOS or Windows, or for another architecture, download the right release asset and pass it as `--binary FILE`.

The machine needs outbound access to the server's edge, over UDP for QUIC or TCP port 443. It takes no connections from outside.

| Flag | Does |
| --- | --- |
| `--type T` | `managed`, `nest` or `workstation`. The default is `managed` |
| `--feature F`, `--label K=V` | The profile's features and the host's labels, repeatable |
| `--agent NAME` | The account sessions act as. The default is the SSH user, or `agent` when that is root |
| `--port N` | SSH's port |

## A dedicated server from its rescue system {#a_dedicated_server_from_its_rescue_system}

Some providers have no installer for the Ubuntu release you want. For those, the recipe `recipes/rescue-install` in the repository installs Ubuntu 24.04 from the provider's rescue system. It sets up a RAID 1 over two disks or one plain disk, with UEFI boot and SSH as root with your key. After the reboot, run `rookery server install root@ADDRESS` or `rookery host add NAME root@ADDRESS` from your machine. With `--invite FILE`, a host invite from `rookery host invite`, the server instead enrols itself on its first boot. Its README has the steps and options.

<danger>
**The recipe erases the disks you give it.** It lists the disks and asks you to type the host name before it wipes them.
</danger>

## Removing a host {#removing_a_host}

A machine made by a provisioner is removed with `rookery machine delete`. For other hosts, this version has no command that removes one. Stop `rookeryd` on the machine to take it offline.
