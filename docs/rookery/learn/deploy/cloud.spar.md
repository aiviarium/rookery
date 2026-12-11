# Cloud machine from a seed {#cloud}

`rookery machine seed` writes cloud-init user data for a machine that no provisioner of Rookery makes, such as a VM at a cloud provider. On its first boot the machine downloads `rookery`, checks its SHA-256 and runs `rookery host join` with the invite in the seed. Rookery doesn't create or pay for the machine: you make it at the provider and paste the seed in as its user data.

The seed is the answer of `invite` of `rookery.hosts` when it is given the address and SHA-256 of the program and the agent account, so a client other than the command line can make one the same way.

## Make the seed {#make_the_seed}

The machine downloads the program from a URL you give, usually a release asset. Take the SHA-256 from the release's `SHA256SUMS`:

```bash
v=v0.21.0   # the release you want
curl -fsSL https://github.com/aiviarium/rookery/releases/download/$v/SHA256SUMS | grep ' rookery-linux-amd64$'

rookery machine seed cloud-1 --type nest --feature docker/engine \
  --binary-url https://github.com/aiviarium/rookery/releases/download/$v/rookery-linux-amd64 \
  --sha256 HEX --out cloud-1.yaml
```

| Flag | Does |
| --- | --- |
| `--binary-url URL` | Where the machine downloads `rookery` |
| `--sha256 HEX` | The program's SHA-256, which the machine checks |
| `--type T`, `--feature F`, `--label K=V` | The host it becomes |
| `--agent NAME` | The account sessions act as, `agent` by default |
| `--out FILE` | Write the seed to a file, mode 0600, instead of standard output |

The seed sets the hostname to the host's name, which is 1 to 63 letters, digits and `-`.

<warning>
**The seed holds an invite.** The invite works once, for a day. Keep the seed private and use it the same day. The machine removes the invite once it has joined.
</warning>

## Make the machine {#make_the_machine}

1. At the provider, make an Ubuntu 24.04 machine and paste the seed as its user data, or cloud-init configuration.
2. Let its firewall allow outbound access to the server's edge, over UDP for QUIC or TCP port 443. The machine takes no connections from outside.
3. Once it has booted, `rookery host list` shows it. Apply its profile with `rookery apply cloud-1`.

When it doesn't show up, look at `/var/log/cloud-init-output.log` on the machine, through the provider's console.

## Incus VMs {#incus_vms}

An Incus VM that Rookery makes doesn't need a seed: the `incus/vm` provisioner enrols it through Incus. See [Machines and provisioners](#learn.use.machines).
