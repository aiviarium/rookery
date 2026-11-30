// The mesh: its certificate authority, the machines that hold certificates, invites for people's machines, and
// revocation.

import { Badge, Button, Empty, Stat, Table } from "@aiviarium/sparrow-client/ui"
import { createSignal } from "solid-js"
import type { CertificateInfo, InviteInfo } from "../api"
import { ago, principalLabel, shortHex, when } from "../format"
import { load } from "../load"
import { type Ctx, Loading, Missing, Page, Section, useAction } from "./common"
import { MeshInviteFlow } from "./invites"

export function meshPlace(ctx: Ctx) {
  return function Mesh() {
    if (!ctx.api.has("rookery.mesh")) return <Missing facet="rookery.mesh" what="The mesh" />
    const status = load(() => ctx.api.mesh.status())
    const certs = load(async () => (await ctx.api.mesh.certificates()).certificates)
    const invites = load(() => ctx.api.mesh.invites())
    const act = useAction(ctx)
    const [inviting, setInviting] = createSignal(false)
    const who = (c: CertificateInfo) => (c.principal ? principalLabel(c.principal) : c.host ? `host ${c.host}` : "")
    const revokeCert = async (c: CertificateInfo) => {
      const reason = await ctx.ui.prompt<string>({
        title: `Revoke ${c.address}?`,
        body: "The machine drops off the mesh at once, until it is enrolled again.",
        field: { key: "reason", kind: "text", title: "Why (for the record)" },
        confirm: "Revoke",
      })
      if (reason === undefined) return
      await act.run(
        "Revoking",
        async () => {
          await ctx.api.mesh.revoke({ variant: "certificate", value: c.fingerprint }, reason)
          await certs.reload()
          await status.reload()
        },
        "Revoked",
      )
    }
    const revokeInvite = async (i: InviteInfo) => {
      const ok = await ctx.ui.confirm({ title: `Withdraw the invite for ${i.label}?`, confirm: "Withdraw", danger: true })
      if (ok)
        await act.run("Withdrawing", async () => {
          await ctx.api.mesh.revokeInvite(i.id)
          await invites.reload()
        })
    }
    return (
      <Page label="Mesh">
        <Loading data={status} what="the mesh">
          {(s) => (
            <>
              <div class="sp-stats">
                <Stat label="Network" value={s.network} />
                <Stat label="Certificates" value={String(s.issued)} />
                <Stat label="Revoked" value={String(s.revoked)} />
              </div>
              <Section title="Certificate authorities" sub="Every machine on the mesh trusts these">
                <Table
                  rows={s.cas}
                  key={(c) => shortHex(c.fingerprint, 16)}
                  columns={[
                    { key: "name", title: "CA" },
                    {
                      key: "role",
                      title: "Role",
                      render: (c) => <Badge tone={c.role === "online" ? "info" : "neutral"}>{c.role}</Badge>,
                    },
                    { key: "signing", title: "Signs", value: (c) => (c.signing ? "yes" : "no") },
                    { key: "notAfter", title: "Expires", value: (c) => when(c.notAfter) },
                    { key: "fingerprint", title: "Fingerprint", value: (c) => shortHex(c.fingerprint) },
                  ]}
                />
              </Section>
            </>
          )}
        </Loading>
        <Section title="Members" sub="The certificates Rookery signed that are valid now">
          <Loading data={certs} what="the certificates">
            {(list) => (
              <Table
                rows={list}
                key={(c: CertificateInfo) => shortHex(c.fingerprint, 32)}
                columns={[
                  { key: "address", title: "Address", sortable: true },
                  { key: "who", title: "Whose", value: who },
                  { key: "groups", title: "Groups", value: (c: CertificateInfo) => c.groups.join(", ") },
                  { key: "notAfter", title: "Expires", value: (c: CertificateInfo) => when(c.notAfter) },
                  {
                    key: "revoked",
                    title: "",
                    render: (c: CertificateInfo) => (c.revoked ? <Badge tone="danger">revoked</Badge> : <span />),
                  },
                ]}
                menu={(c: CertificateInfo) => [
                  { label: "Revoke", danger: true, disabled: c.revoked, run: () => void revokeCert(c) },
                ]}
                empty={<Empty title="No machines yet">Invite a person's machine, or add a host.</Empty>}
              />
            )}
          </Loading>
        </Section>
        <Section
          title="Invites"
          sub="Open invites; each works until it expires or is used up"
          end={
            <Button size="sm" variant="primary" icon="plus" onClick={() => setInviting(true)}>
              Invite a machine
            </Button>
          }
        >
          <Loading data={invites} what="the invites">
            {(list) => (
              <Table
                rows={list}
                key={(i: InviteInfo) => i.id}
                columns={[
                  { key: "label", title: "For" },
                  { key: "kind", title: "Kind" },
                  { key: "uses", title: "Uses left", align: "end" },
                  { key: "expiresAt", title: "Expires", value: (i: InviteInfo) => when(i.expiresAt) },
                  {
                    key: "createdBy",
                    title: "Made by",
                    value: (i: InviteInfo) => `${principalLabel(i.createdBy)}, ${ago(i.createdAt)}`,
                  },
                ]}
                menu={(i: InviteInfo) => [{ label: "Withdraw", danger: true, run: () => void revokeInvite(i) }]}
                empty={<Empty title="No open invites" />}
              />
            )}
          </Loading>
        </Section>
        <MeshInviteFlow ctx={ctx} open={inviting()} onClose={() => setInviting(false)} onMade={() => void invites.reload()} />
      </Page>
    )
  }
}
