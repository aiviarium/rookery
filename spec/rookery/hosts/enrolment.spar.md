# Enrolment {#enrolment}

Every route ends in the same step on the machine. `host join` makes the host's key, enrols
it with the hub on the hub's edge with a [host invite](#hosts.enrolment.host_invite), and
starts the host daemon with its link credential and the hub's URL and pin. Over SSH this is
an install step for a new host only: nothing after it needs SSH.

| Route                       | First contact                                                                                     |
| --------------------------- | ------------------------------------------------------------------------------------------------- |
| A machine on a nest         | The nest's daemon pushes its own program and an invite through the engine's API, without SSH      |
| An existing server          | SSH from the server or the command line, with a key or a password used once                       |
| Any Linux machine           | The [join line](#hosts.enrolment.join_line) run in its shell; needs only outbound connections to the edge |
| A cloud or blank machine    | The [first-boot document](#hosts.enrolment.first_boot_document) as its cloud-init user data, after a stock install |

<term id="host_invite" aliases={["host invite"]}>
What a machine joins with: the hub's edge URL, the hub's pin, the host's id, and a one-time
token of the hub's [enrolment](#sparrow.reference_server.key_sign_in) for the node
`host.<id>`. It is a secret until it is used.
</term>

<term id="join_line" aliases={["join line"]}>
One shell line, run as root on a Linux machine, that installs Rookery's program, checked
against the release's checksums, and joins with a host invite.
</term>

<term id="first_boot_document" aliases={["first-boot document"]}>
A cloud-init user-data document that runs the [join line](#hosts.enrolment.join_line) on a
machine's first boot and sets its host name to the host's name.
</term>

<rule id="invite_once" refs="system.server">
<must>make host invites that work once, for an hour over SSH and for a day in a seed</must>
</rule>

<rule id="invite_token" refs="system.server">
<must>mint the token of each host invite through the hub's enrolment, for the slice it controls, for the host's node alone and for one use</must>
</rule>

<rule id="invite_prints_join" refs="system.server">
<must>answer a host invite with its [join line](#hosts.enrolment.join_line) and its [first-boot document](#hosts.enrolment.first_boot_document) beside the invite, so every client shows the same ways to join</must>
<then>a machine joins from a stock install of a Linux distribution, with no installer of Rookery's own</then>
</rule>

<rule id="invite_seed_options" refs="system.server">
<must>take with `invite` of `rookery.hosts`, beside the host's name, the address of a rookery program to fetch, its SHA-256 and the name of the agent account, and when an address is given make the first-boot document fetch that program, check it against that SHA-256 and run it as that account, refusing a document that cannot be made with `invalid_argument` before it adds a host</must>
<then>`machine seed` is `invite` with these fields, and every client can make a first-boot document for a machine that is to join from a program of its own</then>
</rule>

<rule id="join_key" refs="system.command_line">
<must>make the host's key on the machine itself, of the type `mldsa65-ed25519`, readable only by root, and never send its private half anywhere</must>
</rule>

<rule id="join_enrols" refs="system.command_line">
<must>dial the hub's edge as a [host link](#network.links) does, check the hub's pin, sign in with the host's key and redeem the invite's token for the host's link credential with `sparrow.hub.enroll` `request`</must>
</rule>

<rule id="join_writes" refs="system.command_line">
<must>write the host's id, name, hub URL, pin and link credential only once enrolment has succeeded, then start the host daemon and print the host's node</must>
<then>a join that fails leaves nothing behind, and running it again with a new invite starts afresh</then>
</rule>

<rule id="join_refuses_enrolled" refs="system.command_line">
<must>refuse to join a machine that is enrolled already, saying to remove the host from Rookery first</must>
</rule>

<rule id="joined_node_kept" refs="system.server">
<must>take the node that enrolment added to its slice into its records as the host the invite was made for, and keep that node and its credential in every later commit</must>
</rule>

<rule id="invite_on_stdin" refs="system.server">
<must>pass a host invite to `host join` over SSH on its standard input, never on its command line, and keep it out of the job's parameters and log</must>
</rule>

<rule id="ssh_secret_handling" refs="system.server">
<must>hold a password typed for SSH enrolment in memory only until the job that uses it takes it, never in the job's parameters, its log or a command line</must>
</rule>

<rule id="host_key_confirmed" refs="system.server">
<must>show an SSH host's key and have it confirmed before the first connection, record it, and refuse a changed key</must>
</rule>

<rule id="failed_join_removed" refs="system.server">
<if>a host added over SSH doesn't join</if>
<must>remove it again</must>
</rule>

<rule id="non_root_agent" refs="system.command_line">
<while>enrolling over SSH as a user other than root</while>
<must>run the join with non-interactive sudo and make that user the [agent account](#hosts.hosts.agent_account)</must>
</rule>

<rule id="join_refuses_control_host" refs="system.command_line">
<must>refuse to join the control host as a host of its own; the install makes it a nest when asked</must>
</rule>

<rule id="local_enrol_nest" refs="system.server">
<must>add the server itself as a nest host with the name and features a call gives, a hub link, its credential and a profile, and answer its id, the hub's address, its pin and the credential, when `rookery.local` is asked for `enrol_nest`, which needs `use`</must>
</rule>

<rule id="local_nest_link" refs="system.server">
<must>give the nest on the server the hub's loopback address, so its daemon links without the edge, and refuse `enrol_nest` while the hub's address isn't known yet or a host has the name already</must>
</rule>

<rule id="rookery_local_local_methods" refs="system.server">
<must>offer each `Local` method of `rookery.local` as its declaration gives it: `status` at `use` answers this server's state</must>
</rule>
