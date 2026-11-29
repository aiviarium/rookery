# Spike 4: Sparrow hub and node over real Nebula

## Question

Plan section 7 has every rookeryd dial the hub over Nebula, by WebTransport first and WebSocket as the fallback, with `tun.mtu` 1300. Does WebTransport work through a real Nebula tunnel at that MTU, given QUIC's rule that the first packet is at least 1200 bytes? What latency and throughput do WebTransport and WebSocket get between hub and node, with and without network delay?

## How it was tested

Three machines, each with the official `nebula` v1.12.0 binary and a real TUN device: a lighthouse (10.42.0.1), the hub (10.42.0.2, also runs the measuring client) and the node (10.42.1.1, node `bench`, dials in). `bench/` is one small Go program with Sparrow's Go hub, node and client in it. The measured hop is hub to node over Nebula; the client reaches the hub on its own machine.

- `run.sh`: Docker containers on a Docker bridge (`rk4-net`, 192.168.244.0/24), `--cap-add NET_ADMIN --device /dev/net/tun`.
- `run-incus.sh`: Incus instances on the bridge `rkspike0`, using the profile and image that `spikes/3-incus-tun/run.sh` makes. `NODE_VM=1` puts the node in a VM, which is how the delay numbers below were made: the host has not loaded `sch_netem`, so `tc netem` fails in containers, and only the VM has its own kernel.

For the QUIC check, the node dials in over WebTransport at each `tun.mtu` with quic-go's `InitialPacketSize` at its default (1280) and at smaller values. For the measurements, `tun.mtu` 1300 and `InitialPacketSize` 1252: 2000 unary 64-byte calls, then a 256 MiB byte stream node → hub → client (sha256 checked), once with the default credit and once with `CallOptions.Credit` of 8 MiB, and plain TCP over the same tunnel as a baseline. Delay is netem on the node's outgoing interface, so it adds once to each round trip.

`go.mod` uses `replace github.com/aiviarium/sparrow/go => /phome/Projects/sparrow/go`.

```sh
./run.sh                                       # Docker, about 2 min; cleans up after itself
sg incus-admin -c 'NODE_VM=1 DELAYS="0 1ms 10ms" ./run-incus.sh'   # Incus, node in a VM, about 6 min
```

Both download Nebula into `~/.cache/rkspike-nebula` (set `CACHE`), check it against the release's `SHASUM256.txt`, and remove what they made when done.

## Results

2026-11-29, Linux 7.3.5, Docker 29.9.2, Incus 7.5.1, nebula v1.12.0, quic-go v0.59.0. Other spikes ran on the machine at the same time.

### QUIC's 1200-byte minimum

| `tun.mtu` (largest UDP payload) | Default 1280 | 1200 | 1252 | 1272 | 1273 |
| --- | --- | --- | --- | --- | --- |
| 1300 (1272) | **fails** | ok | ok | ok | fails |
| 1240 (1212) | fails | ok | fails | fails | fails |
| 1220 (1192) | fails | fails | fails | fails | fails |

The same on Docker and on the Incus bridge with the node in a VM. A failure is quic-go's "timeout: no recent network activity": Nebula drops the oversized first packet, and nothing says why.

**quic-go's default first packet does not fit in `tun.mtu` 1300.** It needs `InitialPacketSize` of at most `tun.mtu − 28`. Below `tun.mtu` 1228 WebTransport can't work at all.

### Latency and throughput, `tun.mtu` 1300

Docker, no added delay:

| | Echo p50 | Echo p99 | 256 MiB, default credit | 256 MiB, 8 MiB credit |
| --- | --- | --- | --- | --- |
| Plain TCP over Nebula | | | 227 MiB/s | |
| WebTransport | 355 µs | 3.3 ms | 147 MiB/s | 148 MiB/s |
| WebSocket | 256 µs | 3.2 ms | 102 MiB/s | 163 MiB/s |

Incus bridge, node in a VM (4 vCPU):

| Added round trip | TCP baseline | WT echo p50 / p99 | WT default / 8 MiB | WS echo p50 / p99 | WS default / 8 MiB |
| --- | --- | --- | --- | --- | --- |
| 0 | 131 MiB/s | 460 µs / 3.4 ms | 76 / 71 MiB/s | 301 µs / 2.0 ms | 51 / 83 MiB/s |
| 1 ms | 81 MiB/s | 1.5 ms / 8.8 ms | 57 / 50 MiB/s | 1.4 ms / 6.6 ms | 35 / 74 MiB/s |
| 10 ms | 13.6 MiB/s | 10.9 ms / 20.4 ms | 11.2 / 15.7 MiB/s | 10.7 ms / 11.6 ms | **5.9** / 23.1 MiB/s |

What this says:

- **WebTransport keeps pace with plain TCP over the same tunnel** (58 to 82%) at every delay with the default credit. A larger credit does not help it much. Its leased streams start with 1 MiB, which covers 10 ms at 100 MiB/s.
- **WebSocket's byte streams are held back by credit.** WebSocket carries everything on the shared lane, whose credit is 64 KiB (`DefaultSharedCredit`). At 10 ms that caps a stream near 64 KiB per round trip, 6.4 MiB/s; it measured 5.9. With 8 MiB of credit the same stream does 23 MiB/s, faster than TCP alone, because Nebula and TCP here are the limit, not Sparrow.
- Unary latency is the round trip plus a few hundred µs. The p99 of a few ms at zero delay is the machine under load from the other spikes.
- The 10 ms TCP baseline (13.6 MiB/s) is low for a 10 ms path; netem's default queue limit is a likely cause. Read the 10 ms row as relative.

## Verdict

**Confirmed, with two changes to the plan.**

1. **Set QUIC's `InitialPacketSize` to 1252** (or derive `tun.mtu − 48` to leave room) on every Sparrow WebTransport client and server Rookery runs. Better, make Sparrow's Go WebTransport binding default to 1200 or 1252, since any tunnel under 1308 breaks the default. Keep the plan's floor of `tun.mtu` ≥ 1280 and refuse anything lower.
2. **Give WebSocket links more credit.** Either Rookery sets `sharedCredit` (session `Params`) or a per-call credit of a few MiB on byte streams (apply bundles, file transfer, logs), or Sparrow implements the growth spec section 7.4 already asks for (SHOULD grow the window toward the bandwidth-delay product). The second is the real fix; the first is enough for Rookery now. This matters only on the fallback path, but the fallback is what a node behind a UDP-hostile network uses.
