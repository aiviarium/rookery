# Spike 8: CI on GitHub's Linux runners, and the time from a pre-built image to a host

## Question

Plan section 4, "Keeping CI fast", and section 8: can one CI job run Incus containers, Incus VMs (KVM) and Docker side by side on GitHub's hosted Linux runners? And how long does a machine take from a pre-built image (Ubuntu, Ansible, the `rookery` binary) to an applied host?

## What is here

| File | What it is |
| --- | --- |
| `workflow.yml` | The workflow to run on GitHub. Copy it to `.github/workflows/` and start it by hand. It checks KVM, installs Incus, runs an Incus container, an Incus VM and a Docker container side by side with network, runs spike 3 (`../3-incus-tun/run.sh`) and `time.sh` there, and writes every number to the job summary. Checked with actionlint 1.7.7 (one shellcheck note, on purpose) |
| `Dockerfile` | The pre-built image: `ubuntu:24.04`, `ansible-core`, systemd, iproute2, netplan and the stub binary |
| `stub/` | A stand-in for `rookery`: `version` and `host join` (writes a marker) |
| `playbook.yml` | A trivial playbook: facts, a file, one command |
| `time.sh` | Builds the image, makes the Incus image from the same root file system, and times N machines per engine |

```sh
./time.sh                               # Docker, and Incus when `incus` works in this shell
sg incus-admin -c ./time.sh             # with Incus, in a shell that predates joining the group
N=10 ENGINES=docker ./time.sh
./time.sh clean
```

The Incus part needs the profile `rkspike` that `../3-incus-tun/run.sh` makes. Docker names start with `rk8-`, Incus names with `rkspike8-`; everything is removed at the end unless `KEEP=1`.

## How it was measured locally

One image recipe for both engines: `docker build`, then `docker export` of that image's root file system plus a `metadata.yaml` makes the Incus image (`incus image import`). Per machine: clone and start, `rookery host join` (stub), and `ansible-playbook -c local -i localhost, playbook.yml`. Docker counts start as `docker run -d` until `docker exec` works. Incus counts it as `incus launch` until `systemctl is-system-running` says `running` or `degraded`, since a real host needs systemd.

## Numbers (this machine, 28 cores, btrfs, Docker 29.9.2, Incus 7.5.1, 2026-11-29, N=5)

| Step | Docker | Incus container |
| --- | --- | --- |
| Build the image, cold (`--no-cache`) | 16 s | |
| Build, warm | 0.15 s | |
| Make the Incus image from the Docker image | | 2.2 s |
| Image size | 324 MB | 79 MiB compressed |
| Clone and start, median (min to max) | 0.14 s (0.12 to 0.14) | 0.56 s (0.42 to 1.19) |
| `host join` (stub) | 0.04 s | 0.04 s |
| `ansible-playbook -c local`, trivial | 1.26 s | 1.38 s |
| **Image to applied host, median** | **1.44 s** | **1.99 s** |

From spike 3 on the same machine: an Incus VM from `images:ubuntu/24.04` boots to a working agent in 4.5 to 6.6 s.

So the time is in Ansible's start-up and fact gathering (about 1.3 s), not in the clone. A real apply adds the role's tasks, which no longer install packages when the image has them.

## What stays unverified until the workflow runs

- **KVM on the standard runners.** GitHub's documentation says the Linux runners expose `/dev/kvm` and gives the udev rule the workflow uses. Not seen here.
- **Incus VMs there:** boot time on 4 vCPUs, nested virtualisation performance, and the disk space for a VM image.
- **Incus and Docker side by side on the runner.** The workflow adds `DOCKER-USER` rules for the Incus bridges, because Docker's FORWARD policy is DROP. Whether that is enough there, and whether DHCP works on the runner (it does not here, see below), is what that step reports.
- **The time to install Incus** (Zabbly's packages, or Ubuntu's 6.0 LTS) and to pull the images, which decides whether this job fits the 5-minute budget or needs a cached image.
- **All numbers on a 4-vCPU runner** instead of 28 local cores, and the cold image build against the runner's network.
- **TUN in an unprivileged container on the runner's kernel** (spike 3's script, run there).
- **A pre-built VM image.** Only the container image was built. An Incus VM image needs a disk image (for example from `distrobuilder` or by publishing a configured VM), which the spike did not make.

## Findings on this host

- firewalld puts a new Incus bridge into its `public` zone, which blocks DHCP, DNS, new connections from instances to the host, and forwarding to the internet. Docker's FORWARD DROP adds to it. Building the image in Docker is not affected, since Docker's own bridges are in firewalld's `docker` zone. Spike 3 has the details and the root-only fix. The Incus timings above did not need the network.
- `incus launch` sometimes did not return, although the instance ran (see spike 3). `time.sh` runs the client in the background and polls the instance's state.

## Verdict

**Confirmed locally, the runner part unverified.** A pre-built image gets a machine to an applied host in about 1.5 s with Docker and 2 s with an Incus container here, most of it Ansible's start-up. That supports the plan's proposal of pre-built images and its 20-second budget for an end-to-end test with real machines. Whether GitHub's runners give KVM, Incus and Docker side by side, and in what time, is what `workflow.yml` answers when it runs. If KVM is missing there, VM tests move to the nightly job on a self-hosted or larger runner, and the rest of plan section 4 stays.
