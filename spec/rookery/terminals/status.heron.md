# Program status {#status}

<term id="program_status" aliases={["program status"]}>
What a program in a terminal reports about its work: idle, working, blocked (on a permission, a
question or a sign-in), done or error, with an optional app, title, message and progress. It
follows the Program Status Protocol (OSC 7501).
</term>

<term id="status_socket" aliases={["status socket"]}>
A socket the [terminal holder](#terminals.sessions.terminal_holder) serves, through which a process
in a terminal reports that terminal's [program status](#terminals.status.program_status).
</term>

<rule id="status_from_output" refs="system.host_daemon">
<must>read OSC 7501 reports from a terminal's output into its [program status](#terminals.status.program_status), ignoring malformed reports and records about children</must>
</rule>

<rule id="status_query_answered" refs="system.host_daemon">
<must>answer an OSC 7501 query from the terminal holder itself, whether or not a viewer is attached, ahead of the replies to anything the program writes after it</must>
<then>a program that asks whether the terminal takes status reports gets its answer first, and knows to send them</then>
</rule>

<rule id="status_socket_reports" refs="system.host_daemon">
<must>give every program a terminal starts `ROOKERY_SESSION` and `ROOKERY_STATUS_SOCKET`, and accept on the [status socket](#terminals.status.status_socket) `POST /v1/terminals/<id>/status` with an OSC 7501 report as its body, only from the account's own processes</must>
<then>a CLI's hooks report its state without writing into the terminal</then>
</rule>

<rule id="status_precedence" refs="system.host_daemon">
<must>show a report from the [status socket](#terminals.status.status_socket) over the program's own report in its output</must>
</rule>

<rule id="status_lifetime" refs="system.host_daemon">
<must>clear a source's status on its `state=clear`, when the terminal's foreground process group changes, and when the program ends</must>
</rule>

<rule id="status_shown" refs="system.host_daemon">
<must>carry the [program status](#terminals.status.program_status) as `Session.agent` with its state, what it is blocked on, message, title, app, progress, when it changed and where it came from, announce each change to session watchers, and give no `agent` to a terminal whose program reports nothing</must>
</rule>

<rule id="status_never_guessed" refs="system.host_daemon">
<must_not>infer a program's state from its screen text, the timing of its output or its process name</must_not>
<instead>show what the program reports, or nothing</instead>
</rule>
