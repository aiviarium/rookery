package interfaces

import (
	"github.com/aiviarium/sparrow/go/directoryiface"
	"github.com/aiviarium/sparrow/go/schema"
)

// The platform's interfaces, which its program serves on node magpie until
// it is part of the rookery program.
var (
	// Apps is what apps declare.
	Apps = define("rookery.apps", "1.0.0", "magpie.apps on node magpie",
		"What apps declare about themselves: their collections, kinds of space and settings, in one idempotent declaration with a version.")
	// Data is rows of collections and live queries.
	Data = define("rookery.data", "1.0.0", "magpie.data on node magpie",
		"Rows of the collections apps declare, queried with structured filters, aggregates, history and batches; live queries and change feeds as streams.").
		retire(schema.SpaceType, 174, 181).retire(schema.SpaceService, 2, 2).retire(schema.SpaceMethod, 30, 35)
	// Spaces is spaces.
	Spaces = define("rookery.spaces", "1.0.0", "magpie.spaces on node magpie",
		"Spaces, the shared places rows, documents and entities live in, and the kinds apps contribute.")
	// Entities is entities by URI.
	Entities = define("rookery.entities", "1.0.0", "magpie.entities on node magpie",
		"The things apps register by URI so others can resolve, search, read and reference them.")
	// Documents is documents edited together.
	Documents = define("rookery.documents", "1.0.0", "magpie.documents on node magpie",
		"Documents people edit together: records, content as Markdown, ProseMirror JSON or text, server-side edits, live Yjs sync as byte streams, and saved versions.")
	// Issues is the issues of projects and teams.
	Issues = define("rookery.issues", "1.0.0", "magpie.issues on node magpie",
		"The issues of spaces with a key, such as projects and teams: numbered by the key, with workflow states from the space's settings, priorities, assignees, labels, estimates, due dates, cycles, sub-issues and relations, a manual order for boards, saved views, comments, activity, descriptions as documents, issue:// entities, notifications and a live watch.")
	// Messages is channels and conversations.
	Messages = define("rookery.messages", "1.0.0", "magpie.messages on node magpie",
		"Conversations people write in: channels of spaces, direct and group conversations, threads, edits, deletes, reactions, mentions that notify, read state and unread counts, attachments as blobs, retention, message:// entities, a conversation inbox stream and a live watch.")
	// Sources is repositories, change requests, statuses, actions and
	// timelines.
	Sources = define("rookery.sources", "1.0.0", "magpie.sources on node magpie",
		"What Rookery keeps about code, whichever provider holds it: repositories registered as a version-control facet and a locator, change requests, statuses any app sets, actions apps offer and people run, and a timeline of events. Workflows such as merge queues are apps built on these.")
	// Storage is stored values by key.
	Storage = define("rookery.storage", "1.0.0", "magpie.storage on node magpie",
		"Values by key with revisions, for a namespace's own state, globally, per space or per person.")
	// Settings is declared settings.
	Settings = define("rookery.settings", "1.0.0", "magpie.settings on node magpie",
		"Settings that apps and Rookery declare, resolving from the person, the space, the installation and the default.")
	// Blobs is files by id.
	Blobs = define("rookery.blobs", "1.0.0", "magpie.blobs on node magpie",
		"Files kept by id and hash, sent and read as byte streams.")
	// Topics is durable topics.
	Topics = define("rookery.topics", "1.0.0", "magpie.topics on node magpie",
		"Durable topics with subscriptions, acknowledgements in a bidirectional stream, and dead letters.")
	// Events is events at most once.
	Events = define("rookery.events", "1.0.0", "magpie.events on node magpie",
		"Events delivered at most once to whoever listens now.")
	// Notify is people's inboxes.
	Notify = define("rookery.notify", "1.0.0", "magpie.notify on node magpie",
		"Notifications in a person's inbox, answers, preferences, and a stream of new ones.")
	// Users is people and groups.
	Users = define("rookery.users", "1.0.0", "magpie.users on node magpie",
		"The people who sign in, and the groups grants can name.")
	// PlatformAccounts is the accounts of the platform's own sign-in, until
	// they are Accounts.
	PlatformAccounts = define("rookery.platform.accounts", "1.0.0", "magpie.accounts on node magpie, while the platform's own sign-in is on",
		"The accounts of the platform's own sign-in: invites, roles, deactivation, resets and the caller's own passkeys and password.")
	// PlatformServer is the platform's server itself and its upgrades, until
	// it is Server.
	PlatformServer = define("rookery.platform.server", "1.0.0", "magpie.server on node magpie",
		"The platform's server itself: the version it runs, the newest release, upgrades to it with rollback, and backups.")
	// PlatformLocal is what only the platform's local socket publishes,
	// until it is Local.
	PlatformLocal = defineInternal("rookery.platform.local", "1.0.0", "magpie.local on the local socket",
		"This server's own state, for the command line on the server itself.")
	// Directory is Sparrow's directory interface, which the platform serves
	// from its people records as facet magpie.directory.
	Directory = Foreign(directoryiface.Interface(), "magpie.directory on node magpie",
		"The names, pictures and groups of the people and groups Rookery knows.")
)

// Platform returns the interfaces the platform's program publishes, Access,
// Secrets, Jobs and Audit among them, in the order of its reference.
func Platform() []*Def {
	return []*Def{Access, Apps, Data, Spaces, Entities, Documents, Issues, Messages, Sources, Storage, Settings, Secrets,
		Blobs, Jobs, Topics, Events, Notify, Audit, Users, PlatformAccounts, PlatformServer}
}
