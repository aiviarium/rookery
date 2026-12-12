# Messaging {#messages}

People write to each other in conversations on `rookery.messages`: human discussion with
threads, reactions, mentions, attachments, read state and retention.

<term id="channel">
A named conversation belonging to a [space](#projects.spaces.space), open to whoever the space's
grants reach.
</term>

<term id="direct_conversation" aliases={["direct conversation"]}>
A private conversation between two people, or between one person and themselves, unique per pair.
</term>

<term id="group_conversation" aliases={["group conversation"]}>
A private conversation of up to 50 people whose members may add others.
</term>

<term id="thread">
Replies attached to one top-level message of a conversation, one level deep.
</term>

| Level on a channel's space | Allows                                                                      |
| -------------------------- | --------------------------------------------------------------------------- |
| `view`                     | Reading messages, threads and attachments, and watching the channel         |
| `use`                      | Creating channels, posting, replying in threads and reacting                |
| `manage`                   | Renaming, setting topic, archiving and deleting channels, and deleting any message |

<rule id="conversation_label" refs="system.server">
<must>label a conversation by its name when it has one. For a direct conversation or an unnamed group, use the other members in joining order, falling back to the caller for a conversation with oneself. Leave the actual name unchanged</must>
</rule>

<rule id="channel_access" refs="system.server">
<must>scope every [channel](#projects.messages.channel) to a space, keep channel names unique within a space regardless of case, and govern channel access strictly by the space's grants</must>
<then>`Conversations.channel_access` at `use` answers whether the caller can create a channel in one space, including its first channel. This requires use or manage on an active space. A space the caller cannot see is missing. Given a selection, return its id only for a channel of that space, including an archived channel. Omit the selection for missing channels, channels elsewhere and private conversations</then>
</rule>

<rule id="private_conversations" refs="system.server">
<must>restrict [direct](#projects.messages.direct_conversation) and [group conversations](#projects.messages.group_conversation) to their members alone, ignoring space grants and administrator roles, keep one direct conversation per pair of people, deduplicate unnamed groups by their exact member set, and always create a new group when a name is given</must>
<then>private conversations stay private even from administrators</then>
</rule>

<rule id="group_membership" refs="system.server">
<must>cap a [group conversation](#projects.messages.group_conversation) at 50 members, let any member add people up to that limit or leave, and let only the group's creator remove other members, delete the group or delete another member's message</must>
</rule>

<rule id="archived_conversations" refs="system.server">
<must>keep archived conversations readable, omit them from listings unless requested, and refuse new posts, edits and reactions in them</must>
</rule>

<rule id="messages_and_threads" refs="system.server">
<must>accept Markdown messages up to 40,000 bytes, assign each message a monotonic sequence number within its conversation, keep [threads](#projects.messages.thread) one level deep by folding a reply to a reply into the root message's thread, let only the author edit a message, and leave a deleted message in place with an empty body marked deleted so its thread stays readable</must>
</rule>

<rule id="message_commands" refs="system.server">
<must>say on each message, on a page and on a watch too, whether the caller can edit, add a reaction or delete it. Allow reactions with use or manage on an active conversation and edits by the author with that same access. Allow deletion by the author with use or by a manager, including in an archived conversation. A deleted message offers none of the three. Check the caller's access again on each command</must>
<then>only an undeleted top-level message in a conversation the person can post in accepts a new reply as a thread root. Say so on the message. A deleted root's existing replies are still readable</then>
</rule>

<rule id="reactions" refs="system.server">
<must>let participants add and remove emoji or short-name reactions on a message and report each reaction's count, whether the caller reacted and the first 20 reactors</must>
</rule>

<rule id="mentions_and_search" refs="system.server">
<must>extract entity mentions from message links while ignoring web links, index [channel](#projects.messages.channel) messages in the entity index so search finds them for channel readers and referenced entities list them as backlinks, and never index messages of [direct](#projects.messages.direct_conversation) or [group conversations](#projects.messages.group_conversation) in search</must>
</rule>

<rule id="message_notifications" refs="system.server">
<must>send notifications through `rookery.notify` for mentions (including newly added mentions on edit), messages in direct and group conversations, and replies in channel threads a person takes part in, sending at most one notification per person per message and never notifying the author or anyone who cannot read the conversation</must>
</rule>

<rule id="read_state" refs="system.server">
<must>track each person's furthest read sequence number per conversation, moving it only forward, and report unread top-level messages by others and unread mentions by others with threads included</must>
</rule>

<rule id="attachments" refs="system.server">
<must>allow attaching up to 10 blobs that the caller may read to a message, and let anyone who may read the message read its attached blobs</must>
</rule>

<rule id="message_pages" refs="system.server">
<must>answer a page of messages read back from a point, the newest when none is given, with `next` the seq of the oldest message it holds, to pass as `before` for the older page, and leave `next` out where no older message is left and where the page was read forwards with `after`, so that a view that pages by `next` and `before` reaches every message</must>
</rule>

<rule id="message_watch" refs="system.server">
<must>stream message posts, edits, deletes, reactions, retention removals, conversation updates and the caller's own read-state changes for up to 50 conversations, resuming from an optional change version so nothing posted after a page read is missed, and, for a watched conversation that is deleted or that the caller may no longer read, stop following only that conversation and report it with a `dropped` event while the others keep streaming</must>
</rule>

<rule id="message_watch_end" refs="system.server">
<must>end the watch normally, without an error, once no watched conversation is left, including when every conversation was missing or unreadable at the start: a watch opened on a missing conversation reports it as `dropped` and ends, where earlier versions refused it with `not_found`</must>
</rule>

<rule id="retention" refs="system.server">
<must>resolve message retention in days from the setting `rookery.messages.retention` where 0 keeps messages forever, using the space's value for channels and the installation's value for direct and group conversations, periodically remove expired messages along with their threads and entity index entries, and report each removal to active watches</must>
</rule>

<rule id="rookery_messages_conversations_methods" refs="system.server">
<must>offer each `Conversations` method of `rookery.messages` as its declaration gives it: `add_members` at `use` adds people to a group; `conversation` at `use` answers one conversation; `conversations` at `use` answers the conversations the caller may read, the latest message first; `create_channel` at `use` makes a channel in a space; `delete_conversation` at `use` deletes a channel or a group with its messages: manage on a channel's space, or who made a group; `mark_read` at `use` records how far the caller has read; `open` at `use` answers the direct conversation, or the unnamed group, of the caller and these people, made if it is new; `remove_members` at `use` takes people out of a group: oneself, or anyone for who made it; `update_conversation` at `use` renames a conversation, sets its topic or archives it: manage on a channel's space, or a member of a direct or group conversation</must>
</rule>

<rule id="rookery_messages_messages_methods" refs="system.server">
<must>offer each `Messages` method of `rookery.messages` as its declaration gives it: `delete_message` at `use` deletes a message: its author, or manage on the conversation (a channel's space, or who made a group); `edit_message` at `use` changes a message's text; `inbox` at `use` answers every conversation the caller may read, then each summary change and removal, until the caller ends the call; `message` at `use` answers one message; `messages` at `use` answers a conversation's messages, a page at a time; `post` at `use` posts a message, and tells the people it mentions, and in a direct or group conversation the others; `react` at `use` adds the caller's reaction; `unreact` at `use` takes the caller's reaction away; `watch` at `use` answers each change in up to 50 conversations, until the caller ends the call or loses access to one of them</must>
</rule>
