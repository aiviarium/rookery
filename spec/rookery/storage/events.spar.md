# Events {#events}

Notices that reach whoever listens at that moment and are kept nowhere. An app that needs
delivery to be sure keeps a row or a job instead. Events need nothing of the backend but the
grants of a space.

<term id="event">
A name, the time it was sent, who sent it, a payload of [structured values](#storage.backend.structured_value),
and its audience: certain principals, those who may view a [space](#storage.access.space), or
everyone.
</term>

<rule id="at_most_once" refs="system.server">
<must>deliver an [event](#storage.events.event) at most once, to each subscriber listening when it is sent whose names match it, exactly or as a prefix ending in `*`, and whose principal its audience includes</must>
</rule>

<rule id="space_audience" refs="system.server">
<must>count a subscriber in a space's audience only while its level on the space is at least `view`</must>
</rule>

<rule id="slow_subscriber_drops" refs="system.server">
<must>drop an event for a subscriber more than 256 events behind rather than wait, and tell the sender how many subscribers it reached and how many it dropped for</must>
</rule>

<rule id="events_after_commit" refs="system.server">
<must>send an event about a write only once the write has committed</must>
</rule>

<rule id="rookery_events_events_methods" refs="system.server">
<must>offer each `Events` method of `rookery.events` as its declaration gives it: `publish` at `use` sends an event to those subscribed now; `subscribe` at `use` answers events by name as they are sent, those the caller may receive, until the caller ends the call</must>
</rule>
