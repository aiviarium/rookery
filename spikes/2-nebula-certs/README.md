# Spike 2: Nebula certificate v2, two CAs, blocklist, lighthouse DNS

## Question

Plan section 6 assumes these things about Nebula (v1.12.0, certificate format v2):

1. A CA can be restricted to groups and networks, and signing outside them fails or is refused by peers.
2. Two CAs can be trusted side by side.
3. A blocklist reloads on SIGHUP.
4. The lighthouse serves DNS for the mesh, so `hub.mesh.internal` and `id.mesh.internal` have stable names.
5. Nebula has no intermediate CAs.

## How it was tested

`gen/` makes three CAs with `github.com/slackhq/nebula/cert`, checks the signing rules as a library, and writes a certificate and a config for each container. `run.sh` then starts nine containers with the official `nebula` binary, each with a real TUN device (`--cap-add NET_ADMIN --device /dev/net/tun`, `tun.mtu` 1300) on a Docker bridge. `probe/` is a small static binary inside them that answers on TCP 7000 to 7003, dials, and queries DNS.

| CA | Networks | Groups |
| --- | --- | --- |
| `rookery-online` | 10.42.0.0/16 | host, node, machine, user |
| `rookery-offline` | 10.42.0.0/16 | hub, rookery, lighthouse, ops |
| `rookery-narrow` (only to show a limit) | 10.42.1.0/24 | host |

Every host trusts all three CAs (`pki.ca` holds all three PEMs). Two hosts carry *forged* certificates: correctly signed with the online CA's key, but outside its limits. That is what someone who stole the online key could make. `gen` makes them by presenting the CA to `SignWith` without its limits, so the issuer fingerprint and the signature are the real CA's.

```sh
./run.sh            # about 30 s; prints PASS or FAIL per check and removes what it made
KEEP=1 ./run.sh     # keep the containers to look around; ./run.sh clean removes them
```

It needs Docker, Go and curl, and no root. It downloads the Nebula release into `~/.cache/rkspike-nebula` (set `CACHE` to change it) and checks it against `SHASUM256.txt`. Docker objects: network `rk2-net` (192.168.242.0/24), containers `rk2-*`, image `rk2-nebula`.

## Results

38 of 38 checks passed on 2026-11-29 (Linux 7.3.5, Docker 29.9.2, Nebula 1.12.0).

**1. Restrictions: confirmed, with one limit that changes the plan.**

- Signing a group or a network outside the CA fails, in the library and in `nebula-cert sign` ("certificate contained a group not present on the signing ca: hub"). So does a certificate that outlives its CA.
- Peers refuse forged certificates at the handshake, also when the signature is valid. a and the lighthouse log `verify cert: certificate contained a group not present on the signing ca: hub`. A forged address outside the CA's networks is refused the same way.
- **The limit:** the network check compares prefix lengths too. A CA limited to 10.42.1.0/24 refuses to sign 10.42.1.50/16, and signs only 10.42.1.50/24 or narrower (`cert/ca_pool.go`, `checkCAConstraints`). A host routes only its own certificate's network. So the host from that CA (`narrow`, 10.42.1.4/24) reaches 10.42.1.1 but not the hub at 10.42.0.2, and the hub cannot reach it either.
- So **networks cannot keep the online CA out of the infrastructure range** while hosts and the hub share one /16. Both CAs have to be limited to 10.42.0.0/16. The online CA can then sign a host certificate at an infrastructure address (`impostor`, 10.42.0.9), and that host can talk to others.
- What does keep infrastructure apart is **groups, plus firewall rules that name the CA**. Nebula's firewall matches `group` and `ca_name` (or `ca_sha`) together, on inbound and on outbound rules:
  - `ops -> a:7002` passes a rule for group `ops` with `ca_name: rookery-offline`.
  - An outbound rule on a sends to port 7003 (standing in for the hub's port) only to group `hub` from the offline CA. a reaches the real hub on 7003 but not the impostor on 10.42.0.9.

**2. Two CAs side by side: confirmed.** Hosts from the online CA and the hub and ops from the offline CA reach each other both ways. The CA rotation in the plan (add the new CA, re-issue, drop the old one) is the same mechanism with a third PEM in `pki.ca`; it was not run separately.

**3. Blocklist on SIGHUP: confirmed.** Adding b's fingerprint to `pki.blocklist` on a and sending SIGHUP: a logs "Blocklisted certificates fingerprintCount=1" at once, and tears down the tunnel to b 1.2 to 2.5 s later. That delay is the connection manager's tick (`timers.connection_alive_interval`, 2 s here). After that, neither side can reach the other, and a still reaches the hub. Note that only the side with the blocklist enforces it. Every host must get it, which is what the plan says.

**4. Lighthouse DNS: partly confirmed.** With `lighthouse.serve_dns: true` the lighthouse answers A queries for the certificate name of every host that has talked to it, and for itself (`hub.mesh.internal` gives 10.42.0.2). But it serves **one name per host, the certificate's name**. `id.mesh.internal`, a second name for the hub's host, does not exist (NXDOMAIN). TXT records are answered only to the lighthouse itself and take an overlay address as the name (`dns_server.go`); this spike did not get one answered and does not rely on them. (The error text of a failed lookup names 127.0.0.11, Docker's resolver, but `probe` sends every query to 10.42.0.1.)

**5. No intermediate CAs: confirmed.** `TBSCertificate.Sign` with a signer refuses `IsCA` ("can not sign a CA certificate with another"). A certificate whose issuer is a host certificate is not trusted ("could not find ca for the certificate"): a CA pool holds roots only, and `nebula-cert ca` has no way to name a signer.

## Verdict

**Confirmed**, except for two points where the plan must change:

1. **Restrict the CAs by groups, not by address ranges.** Give both CAs the whole overlay (10.42.0.0/16), and the groups as planned. Keep infrastructure apart with firewall rules that name the CA: every host's outbound rule to the hub's ports wants `group: hub` with `ca_name` of the offline CA, and the lighthouse rules likewise. Rookery writes these rules anyway (section 6). Then a stolen online key gives host identities and host addresses, including addresses in the infrastructure range, but no traffic to or from infrastructure ports. Sparrow's pin and link credentials still guard the hub on top of that. The address plan (infrastructure in 10.42.0.0/24) can stay for readability, but it is not a security boundary.
2. **Lighthouse DNS gives one name per host.** `id.mesh.internal` needs another answer. Options: name the control host's certificate after the one name both use, put Zitadel on its own overlay address with its own certificate (a second Nebula instance on the host, or `unsafe_routes`), or have `rookery mesh join` write a hosts entry or a tiny resolver for `*.mesh.internal`. My recommendation is the last: Rookery knows every name it allocates, and the lighthouse's DNS is then not needed for the hub or Zitadel at all.
