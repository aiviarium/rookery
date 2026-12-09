# Messages {#messages}

People write to each other in conversations. A conversation is one of three kinds:

| Kind | What it is |
| --- | --- |
| channel | Belongs to a space, such as a project or a team. Anyone with a grant on the space may read it |
| direct | Between two people, or a person and themselves |
| group | Between up to 50 people, who can add others |

Clients call the facet `rookery.messages` on node `rookery`. A plugin's client module calls it through the console's session, as the person signed in.

Topics in `rookery.topics` are something else: queues that services publish to and subscribe to, not conversations for people.

## Who may do what {#who_may_do_what}

A channel's access is its space's, and a project inherits its team's grants.

| Level on the space | Can |
| --- | --- |
| view | Read the channel and watch it |
| use | Make channels, post, answer in threads and react |
| manage | Rename, archive and delete channels, and delete anyone's message |

A direct or group conversation belongs to its members alone. Grants don't reach it, and neither does being an administrator. Any member of a group can add people. A member can leave, and the person who made the group can take anyone out or delete it.

Only a message's writer edits it. The writer can delete it, and so can whoever manages the conversation.

## Opening a conversation {#opening_a_conversation}

`Conversations.createChannel` makes a channel in a space. Its name is unique in the space, whatever the case.

`Conversations.open` takes the other people and answers their conversation with the caller. With one other person, it's their direct conversation; with none, the caller's own. With two or more, it's the group of exactly those people that has no name. Each of these is made the first time. With a name, `open` always makes a new group.

`Conversations.conversations` lists what the caller may read, the latest message first. Archived conversations are left out unless asked for. Each comes with how far the caller has read it:

| Field | Holds |
| --- | --- |
| `readSeq` | The last message the caller read |
| `unread` | Messages after that by others, outside threads |
| `mentions` | Messages after that by others that mention the caller, threads included |

`Conversations.markRead` moves `readSeq` on. It never moves back.

## Messages {#messages}

A message's text is Markdown, up to 40,000 bytes. Each message has a `seq`: its place in the conversation, from 1. `Messages.messages` reads a page of them, newest last, 50 at a time unless asked for up to 200. Pass `before` to page back, or `after` to read forward from a point.

| To | Call |
| --- | --- |
| Answer in a thread | `Messages.post` with `thread`. An answer to an answer joins the same thread, which is one level deep |
| Attach files | `Messages.post` with up to 10 blob ids, put first through `rookery.blobs` |
| Edit | `Messages.editMessage` |
| Delete | `Messages.deleteMessage`. The message stays in its place, empty and marked deleted. Answers in its thread can still be read |
| React | `Messages.react` and `Messages.unreact`, with an emoji or a short name such as `:ship:` |

The caller can attach only files they may read. Once attached, a file can be read by anyone who may read the conversation.

A link to an entity mentions it: `[Ada](user://<id>)`, `issue://ROOK-12` or `document://<id>`. Web links don't count. A message in a channel is an entity too, `message://<id>`. So it shows in search for those who may read the channel, and an issue or document it mentions lists it among its references. Messages in direct and group conversations stay out of search.

## Notifications {#notifications}

Rookery sends these through `rookery.notify`, so people can mute each kind:

| Kind | Sent to | When |
| --- | --- | --- |
| `rookery.messages.mention` | Those mentioned | A message mentions them, or an edit newly does |
| `rookery.messages.direct` | The other members | Someone writes in a direct or group conversation |
| `rookery.messages.reply` | Those in the thread | Someone answers in a thread of a channel |

Each person gets one notification for a message, and nobody is told of their own messages or of a conversation they can't read.

## Watching {#watching}

`Messages.inbox` streams every conversation the caller may read, including archived ones. It starts with a `snapshot` of them. Then it sends `changed` when a conversation updates and `removed` when one is deleted or access is lost.

`Messages.watch` follows messages in up to 50 conversations. It sends each message as it's posted, edited, deleted or reacted to, and the conversation whenever it changes or the caller reads further on another device. Start it from the `version` of a page of messages, so nothing posted in between is missed. When a conversation is deleted, or the caller can no longer read it, the watch sends a `dropped` event for it. The others keep streaming, and the watch ends when none is left.

## Retention {#retention}

The setting `rookery.messages.retention` is how many days a message is kept after it's posted. The default, 0, keeps messages. A channel takes its space's value, so a team can set it for its projects. Direct and group conversations take the installation's value. A thread goes when its first message does. Rookery removes old messages every hour, and a watch learns of each one removed.
