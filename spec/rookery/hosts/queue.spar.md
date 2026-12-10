# Queuing heavy commands {#queue}

Several agents on one host start heavy commands together, and each sizes itself for the whole machine. The host keeps a queue, so they take turns. It orders work: it never limits or measures what a command uses.

<rule id="queue_tiers" refs="system.host_daemon">
<must>offer the tiers of heavy commands the host's own configuration sets, each with the number of commands that may run at once, reread when the configuration changes; where the host sets none, offer `heavy` for a quarter of the host's processors and `medium` for half of them, at least one each, and a longest timeout of two hours</must>
<rationale>a command asks for a tier, never a number, so an agent calls the same way on every host</rationale>
</rule>

<rule id="queue_acquire" refs="system.host_daemon">
<must>give a place in a tier to a local caller that asks when `rookery.host` is called to `Queue.acquire`, in the order the callers came, as soon as fewer commands than the tier allows are running, and answer each change of the caller's position until it has the place</must>
</rule>

<rule id="queue_refused" refs="system.host_daemon">
<must>refuse an unknown tier, naming the tiers, a call from a caller that is not local, and a call without a timeout when `Queue.acquire` is called</must>
</rule>

<rule id="queue_clamp" refs="system.host_daemon">
<must>cut a timeout above the host's longest to it, and tell the caller the longest</must>
</rule>

<rule id="queue_release" refs="system.host_daemon">
<must>free a place when the call that holds it ends, whatever ends it, and when the command has run for its timeout, after telling the caller that the place expired</must>
<rationale>a command or an agent that dies, or a stuck command, never holds up the rest</rationale>
</rule>

<rule id="queue_restart" refs="system.host_daemon">
<must>give a place at once, even above the tier's number, to a caller that says its command is already running, so a restart of the daemon loses no command that still runs</must>
</rule>

<rule id="queue_visible" refs="system.host_daemon">
<must>answer each tier with the commands that run and those that wait, each with its program, process, account, when it started and its timeout, when `rookery.host` is called to `Queue.list`, and the same again at each change until the call ends when it is called to `Queue.watch`, to a caller that may use the host and to a local caller</must>
</rule>

<rule id="rookery_host_queue_methods" refs="system.host_daemon">
<must>offer each `Queue` method of `rookery.host` as its declaration gives it: `acquire` to a local caller gives a place in a tier and answers its progress as a stream, holding the place until the call ends; `list` at `use` answers the tiers with what runs and waits; `watch` at `use` answers the same, then each change, until the caller ends the call</must>
</rule>

<rule id="box_run" refs="system.command_line">
<must>run a command on the host once it has a place, when `box run` is given a tier, a timeout and the command, as a child of its own that shares its input and output, with the tier and its own process in `ROOKERY_QUEUE`, and exit with the command's exit status</must>
</rule>

<rule id="box_wait" refs="system.command_line">
<must>say on the error output what it waits for and since when, and give up after the time `--wait` gives, or at once with `--no-wait`, with exit status 75</must>
</rule>

<rule id="box_timeout" refs="system.command_line">
<must>stop a command that runs past its timeout, or whose place expired, with a stop signal to its process group and a kill 10 seconds after, and exit with status 124</must>
</rule>

<rule id="box_signals" refs="system.command_line">
<must>pass signals sent to it on to the command's process group</must>
</rule>

<rule id="box_resume" refs="system.command_line">
<must>ask for the place again with the time left, saying the command already runs, when the daemon's answer ends while the command runs, trying every 2 seconds</must>
</rule>

<rule id="box_nested" refs="system.command_line">
<when>`ROOKERY_QUEUE` is set</when>
<must>run the command at once without queuing, under the same timeout, and say so</must>
<rationale>a command that holds a place and runs another queued command must not wait for itself</rationale>
</rule>
