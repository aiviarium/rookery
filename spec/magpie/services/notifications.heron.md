# Notifications {#notifications}

Each person has an inbox on `magpie.notify` where Magpie's services, apps and other nodes deliver
notices and prompts.

<term id="notification">
A message in a person's inbox carrying a [kind](#services.notifications.notification_kind), title,
optional body, optional entity link, optional sender data, optional offered answers, read timestamp
and chosen answer.
</term>

<term id="notification_kind" aliases={["notification kind"]}>
A dotted identifier naming a category of notification, such as `magpie.mention` or
`magpie.issues.assigned`, that people may mute or route individually.
</term>

<rule id="who_sends" refs="system.server">
<must>allow only nodes and administrators to send notifications to people, and restrict each node to [notification kinds](#services.notifications.notification_kind) under its own namespace</must>
</rule>

<rule id="muted_kinds" refs="system.server">
<must>put a [notification](#services.notifications.notification) in a person's inbox unless they have muted its kind, and keep each person's per-kind mute and system-notification preferences</must>
</rule>

<rule id="read_state" refs="system.server">
<must>list a person's notifications newest first with the total unread count, allow filtering to unread notifications alone, and let a person mark specific notifications or all notifications read</must>
</rule>

<rule id="answer_once" refs="system.server">
<must>accept one offered answer per [notification](#services.notifications.notification), mark the notification read when answered, refuse any unoffered or second answer, and deliver an event carrying the answer to the notification's sender</must>
</rule>

<rule id="live_inbox" refs="system.server">
<must>stream new notifications to a person's watch as they arrive until the caller ends the call</must>
</rule>

<rule id="magpie_notify_notify_methods" refs="system.server">
<must>offer each `Notify` method of `magpie.notify` as its declaration gives it: `answer` at `use` gives one of a notification's answers, once; `list` at `use` answers the caller's notifications, newest first, and how many are unread; `mark_read` at `use` marks some of the caller's notifications read, or all of them, and answers how many changed; `preferences` at `use` answers the caller's preferences; `send` at `use` puts a notification in a person's inbox, unless they muted its kind; `set_preference` at `use` mutes a kind for the caller, or hears it again; `watch` at `use` answers the caller's new notifications as they come, until the caller ends the call</must>
</rule>
