# Security

## Where Rookery is meant to run

Rookery manages machines with root access, so it matters where its parts can be
reached from.

**Only the edge faces people.** A server's host firewall lets in SSH and the
edge: the hub's port and the sign-in's HTTPS on the edge address. With
`--private` the edge is on a private network (a LAN, WireGuard or Tailscale),
and with a relay nothing but SSH is open on the server. Everything else listens
on loopback.

For each part:

- **The hub** checks every caller: people by their OpenID access tokens,
  Rookery and the hosts by link credentials. Grants decide what each may call,
  and `manage` on a host means root on it.
- **The edge** carries TLS for the hub and the sign-in: certificates from
  Let's Encrypt on a public address, or from Rookery's own CA on a private
  one. Clients pin the hub's key.
- **The server's secrets** are files in `/var/lib/rookery/secrets`, readable
  by root or the `rookery` account. Secrets in the database are sealed. The
  local socket gives root on the server admin access without a token, for
  break-glass.
- **`rookeryd`** on a host dials out to the hub and listens only on a unix
  socket, where box and services reach it. It knows the agent by the socket's
  peer credentials.
- **Invites** are one-time credentials: a host invite works for an hour at
  most. Treat them as passwords until they are used.
- **The agent account** is for coding agents, which run code they wrote
  themselves. Don't put anything on a host that an agent on it shouldn't be
  able to read.
- **Plugins** run their tasks as root on the hosts that apply them, and their
  feature services on those hosts. The server runs none of their code: it
  only reads their definitions. Install only ones you trust, from sources
  pinned by commit.
- **Machines in Docker** are privileged containers: root in one is root on the
  node.

A host is an agent's workspace and should be treated as one. Give it
credentials with the narrowest scope that does the job, and assume that what
is on it can leak.

## Supported versions

Fixes go into the latest release. Rookery is at 0.x and older releases aren't
maintained.

## Reporting a vulnerability

Please don't open a public issue. Use **Report a vulnerability** under the
repository's Security tab, which opens a private report to the maintainer.

Say what you found, how to reproduce it and what an attacker gains. You'll get
an answer within a week. Once a fix is released, the report is published with
credit to you, unless you'd rather not be named.

Things that follow from the section above aren't vulnerabilities. Examples are
`manage` on a host giving root there, or root on the server reaching the local
socket. Ways around those limits are, such as a caller with `view` doing
something only `manage` may, a port reachable from outside that the firewall
should close, or a call getting in without a credential.
