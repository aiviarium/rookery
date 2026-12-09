# Topics {#topics}

Durable topics with subscriptions, acknowledgements, dead letters and retries.

<rule id="magpie_topics_topics_methods" refs="system.server">
<must>offer each `Topics` method of `magpie.topics` as its declaration gives it: `consume` at `use` consumes a subscription: messages out, acknowledgements in, in one call; `dead_letters` at `use` answers the dead letters of a topic; `discard` at `use` throws a dead letter away; `inspect` at `use` answers a topic's newest message, its subscriptions and their lag; `publish` at `use` publishes messages to a topic of the caller's, kept for every subscription; `retry` at `use` delivers a dead letter to its subscription again, before newer messages</must>
</rule>
