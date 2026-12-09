# This server's own state {#local}

The state of one `magpie serve`, and the invites it makes for Magpie's own sign-in.

<rule id="magpie_local_local_methods" refs="system.server">
<must>offer each `Local` method of `magpie.local` as its declaration gives it: `invite` at `use` makes an account of Magpie's own sign-in, inactive until the link is used; `status` at `use` answers this server's state</must>
</rule>
