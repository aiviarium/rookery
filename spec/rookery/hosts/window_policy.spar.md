# Windows on a host's desktop {#window_policy}

The desktop of a host opens windows nobody is watching: permission prompts,
keyring unlocks, crash reports and update notices. A host acts on them by
rules written down as policy.

<rule id="window_watch" refs="system.host_daemon">
<must>watch the host's desktop for windows that appear, with each window's id,
class, title, owning process and program, and take the window's first matching
rule from the policy</must>
</rule>

<rule id="window_rules" refs="system.host_daemon">
<must>read the window rules in this order, the first match winning: the JSON
files of `/etc/rookery/window-rules.d/` sorted by name, then the profile's
`windowRules` setting in `/etc/rookery/window-rules.json`, then the built-in
defaults, and reload them when a file changes; a rule matches all the regular
expressions it gives for the window's class, title and program, and needs at
least one of them</must>
<then>a plugin installs rules for the windows its programs open, and a profile
adds rules of its own</then>
</rule>

<rule id="window_defaults_dismiss_only" refs="system.host_daemon">
<must>dismiss windows whose class starts with `apport` or whose title is
"System program problem detected", and windows whose class is `update-notifier`
or `update-manager`, in the built-in defaults, and leave every other window
alone</must>
<then>accepting a prompt weakens it, so only a rule someone wrote accepts, never
a built-in default</then>
</rule>

<rule id="window_actions" refs="system.host_daemon">
<must>act on a matched window as its rule says: `dismiss` presses Escape in it
and closes it when it is still there a second later; `close` closes it;
`accept` activates it and presses the rule's keys, `Return` unless it says
otherwise; `leave` does nothing</must>
</rule>

<rule id="window_events" refs="system.host_daemon">
<must>report every window that opens and what the policy did with it, with its
id, class, title, program, pid, the rule that matched, the action and when,
through `rookery.host` `Desktop.report_window`, which only a caller on the host
itself may use, and offer them through `Desktop.watch_windows` as the last
twenty first and then each as it is reported</must>
</rule>

<rule id="window_log" refs="system.host_daemon">
<must>log each window the policy reports with its class, the rule that matched
and the action taken</must>
<then>an accepted prompt can be traced back to the rule that accepted it</then>
</rule>
