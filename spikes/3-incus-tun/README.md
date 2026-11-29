# Spike 3: TUN in unprivileged Incus containers and in an Incus VM

## Question

Plan section 6, "Containers and machines": can every instance Rookery makes run Nebula with its own TUN device, given a profile that adds `/dev/net/tun`? In particular an unprivileged container on the target kernel and Incus version, and a VM.

## How it was tested

`run.sh` does everything and prints a PASS or FAIL line per check:

```sh
sg incus-admin -c ./run.sh          # or ./run.sh in a shell that has the group
KEEP=1 ./run.sh                     # keep the instances; ./run.sh clean deletes them
./run.sh purge                      # also the images, the profile rkspike and the bridge rkspike0
```

- Nebula is the official release, v1.12.0, `nebula-linux-amd64.tar.gz`, checked against the release's `SHASUM256.txt`. It is cached in `~/.cache/rkspike3` (set `CACHE` to change it).
- A bridge `rkspike0` (10.77.0.0/24) and a profile `rkspike` with a root disk on pool `default`, a NIC on the bridge, and `/dev/net/tun` as a `unix-char` device. The `default` profile is not touched.
- Three instances from `images:ubuntu/24.04`, copied once to local aliases: `rkspike3-c1` (container, the lighthouse), `rkspike3-c2` (container) and `rkspike3-v1` (VM, 2 CPUs, 2 GiB). The containers are unprivileged: uid 0 inside maps to host uid 400000000.
- A CA and three certificates made with `nebula-cert`, overlay 10.42.0.0/16, `tun.mtu` 1300. Nebula runs as a transient systemd unit inside each instance.
- Checks: the TUN device comes up with MTU 1300, ping both ways between container and VM, a 1300-byte packet passes with DF set and a 1301-byte one is refused, latency, and 1 GiB TCP transfers with `nc` where the receiver counts the bytes.

## Numbers

Host: openSUSE Tumbleweed, kernel 7.3.5, Incus 7.5.1, btrfs pool, 28 cores. The VM runs Ubuntu's kernel 6.8.0. One run, 2026-11-29, 13 of 13 checks passed:

| What | Result |
| --- | --- |
| Two containers launched (local image, btrfs) | 0.4 s |
| VM launched until its agent answers | 4.5 to 6.6 s |
| nebula1 up with MTU 1300 | in both containers and the VM |
| Ping, container to container, overlay | 0.19 ms average |
| Ping, container to VM, overlay | 0.33 ms average (bridge alone: 0.14 ms) |
| 1300-byte packet with DF | passes; 1301 bytes is refused locally |
| 1 GiB TCP, container to container, overlay | 3.2 Gbit/s |
| 1 GiB TCP, container to VM, overlay | 2.0 Gbit/s |
| 1 GiB TCP, container to VM, bridge without Nebula | 21.5 Gbit/s |

## Findings on this host

- **DHCP does not work on a new Incus bridge here.** firewalld is active and puts `rkspike0` into its default zone, `public`. That zone refuses DHCP and DNS from the instances to dnsmasq on the host, and new connections from an instance to the host (TCP to 10.77.0.1 is refused at once). Forwarding to the internet is blocked as well, by firewalld and Docker's FORWARD policy. Traffic between instances on the bridge is not affected (it is bridged, and `br_netfilter` is not loaded), and the host can open connections to instances. The spike works around this inside Incus only: static addresses in netplan, files pushed with `incus file push`, no internet needed. The proper fix needs root: `firewall-cmd --zone=trusted --change-interface=rkspike0 --permanent` (Incus documents this). Rookery's install will have to do the same, or check for it in preflight (plan section 15).
- **A new VM's clock can be up to a second behind the host.** The first run failed in the VM: Nebula said the certificate was "expired" when it was not yet valid, because `nebula-cert` sets `notBefore` to the second of signing and the VM's clock comes from an RTC with one-second resolution. Rookery's signer should set `notBefore` a minute or so in the past. The script waits two seconds instead.
- **`incus launch` sometimes did not return** (client 7.5.1) although no operation was left, and twice an instance launched right after another of the same name was deleted was not there afterwards. Launching with a fresh name always worked. The script gives the client 60 s and then goes by the instance's state. I did not find the cause.

## Verdict

**Confirmed.** Nebula with a TUN device runs in unprivileged Incus containers (kernel 7.3.5, Incus 7.5.1) with only the `unix-char` device in the profile, and in an Incus VM, where the device in the profile is ignored and the guest's own `/dev/net/tun` is used. MTU 1300 holds end to end. No change to the plan, apart from the two notes above: the install must put the Incus bridge in a trusted firewall zone where firewalld runs, and certificates should be backdated.

Not covered: privileged containers (not needed), other distributions as guests, and Incus on another kernel. The CI workflow (`../8-ci/workflow.yml`) runs this script on GitHub's runner kernel.
