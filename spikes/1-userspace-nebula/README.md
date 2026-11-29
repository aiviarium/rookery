# Spike 1: Nebula in user space, with Sparrow over it

## Question

Plan section 6 proposes that the CLI and the desktop app embed Nebula in user space: the `service` package of `github.com/slackhq/nebula` on gVisor's netstack, with no TUN device, no root and no daemon. Does that work in a Go process for TCP and UDP, dialing and listening, and does Sparrow run over it, both WebTransport (quic-go on the overlay's UDP) and WebSocket? Is it stable?

## How it was tested

Everything runs in one Go process: a CA made with `nebula/cert` (v2), a lighthouse and two members, each a full Nebula instance on `127.0.0.1` with its own user-space stack (`mesh.go`). Sparrow's Go hub listens on member 1's overlay address. Node `bench` dials in from member 2, and a client from the lighthouse's stack, so every call crosses two Nebula hops (`sparrow.go`).

`usnet/` is a copy of nebula v1.12.0's `service` package with two changes, both marked. Upstream lacks them:

- **`ListenUDP`.** Upstream `Service.Listen` takes TCP only, and `DialContext("udp")` gives a socket bound to one peer, so nothing can serve QUIC on the overlay. `ListenUDP` is three lines over gVisor's `gonet.DialUDP` with no remote address.
- **`LinkMTU`.** Upstream hard-codes the netstack's MTU to 1280. Left at 1280 here.

Two small Sparrow changes made the client side possible. Both are part of the `rookery-prereqs` branch:

- `webtransport.DialOptions.DialAddr` and `node.DialOptions.DialAddr` let the QUIC connection run over any `net.PacketConn` (here the netstack's UDP).
- WebSocket needed no change: `node.DialOptions.HTTPClient` with a `DialContext` reaches the netstack's TCP.

`go.mod` uses `replace github.com/aiviarium/sparrow/go => /phome/Projects/sparrow/go`, so it builds against those changes.

```sh
go test -v -run 'TestTCP|TestUDP|TestQUIC|TestSparrow' .   # about 5 s
SPIKE_SOAK=1h go test -v -timeout 70m -run TestSoak .       # the soak
SPIKE_LOG=1 ...                                             # Nebula's own warnings on stderr
```

## Results

2026-11-29, Linux 7.3.5, 28 cores, Go 1.27.4, nebula v1.12.0, quic-go v0.59.0. Everything in one process, so every number includes the encryption of all three Nebula instances and two netstacks on the same CPU.

| Check | Result |
| --- | --- |
| TCP: listen on member 1, dial from member 2 | First dial 2 ms, through the lighthouse. 64 MiB echoed both ways at once: 75 MiB/s each way. A 64-byte round trip: p50 134 µs, p99 191 µs |
| UDP: `ListenUDP` on member 1, a dialed socket on member 2 | Datagrams both ways. Datagrams up to 1400 bytes arrive: gVisor fragments IP above the 1280-byte link MTU, and Nebula carries the fragments |
| QUIC with quic-go's default first packet (1280 bytes) and with 1252 | Both connect. Over user space the default is fine, because of the fragmentation. Over real TUN it is not (spike 4) |
| Sparrow over WebTransport (client → hub → node, two Nebula hops) | Node dial-in 2 ms. Unary 64-byte echo p50 241 µs, p99 495 µs. 64 MiB download 85 MiB/s |
| Sparrow over WebSocket | Dial-in 1 ms. Echo p50 368 µs, p99 611 µs. Download 55 MiB/s |

### Soak

57 minutes, not a day (stopped a few minutes short of the hour when the phase was wrapped up) (`TestSoak`, log in `soak.log`). The same set-up, with one client per binding calling echo as fast as it can with 4 calls in flight, and downloading 16 MiB every 10 s. The node reconnects by itself if the link drops (`RunDial`). During the hour other spikes ran on the same machine, so latency has noise from them.

| | WebTransport | WebSocket |
| --- | --- | --- |
| Echo calls | 33.7 million, 0 errors | 31.1 million, 0 errors |
| 16 MiB downloads | 334, 0 errors | 320, 0 errors |
| Typical minute, p50 / p99 | 340 µs / 1 to 4 ms | 350 µs / 1 to 4 ms |
| Slowest call in any minute | 44 ms | **7.2 s**; over 1 s in 31 of 57 minutes |
| Reconnects | not counted; with 0 call errors there were likely none | same |

Heap stayed between 57 and 97 MiB and goroutines between 240 and 251, with no upward trend: no leak in an hour.

The WebSocket stalls of 1 to 7 s are not errors, but they are real. Every call on WebSocket shares one TCP connection and the shared lane's 64 KiB credit (spike 4), so a 16 MiB download running at the same time can hold echo calls back. WebTransport gives each stream its own QUIC stream and never stalled. This was not chased further; spike 4's verdict (more credit on WebSocket, or growing credit) is the likely fix, and it should be checked with a test that runs a download and unary calls together over WebSocket.

## Verdict

**Confirmed**, with two things to do.

1. **The service package needs a UDP listener.** Upstream can't serve QUIC on the overlay. A client only dials, so the CLI and the desktop app could use upstream as it is, but a Rookery component that listens in user space can't. Either keep a small fork of the package (about 400 lines, MIT) or send the ~10-line `ListenUDP` upstream. I'd send it upstream and keep the fork until it lands.
2. **Pin the netstack's MTU to the TUN MTU (1300)** when the package allows it, so user-space and system Nebula behave the same. With 1280 it works, but only because gVisor fragments.

Throughput in user space (55 to 85 MiB/s through two hops in one process) is far below Nebula with TUN (spike 3: 3.2 Gbit/s between containers). It's ample for the CLI and the desktop app, which only sign in, call and run terminals. Bulk transfers such as apply bundles go between rookery and rookeryd, and those use system Nebula.
