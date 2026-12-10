package interfaces

import (
	"github.com/aiviarium/sparrow/go/directoryiface"
	"github.com/aiviarium/sparrow/go/schema"
)

// The platform's interfaces, which rookery serve publishes on node rookery
// beside its own.
var (
	// Apps is what apps declare.
	Apps = define("rookery.apps", "1.0.0", "rookery.apps on node rookery",
		"What apps declare about themselves: their collections, kinds of space and settings, in one idempotent declaration with a version.")
	// Data is rows of collections and live queries.
	Data = define("rookery.data", "1.1.0", "rookery.data on node rookery",
		"Rows of the collections apps declare, queried with structured filters, aggregates, history and batches; live queries and change feeds as streams.").
		retire(schema.SpaceType, 174, 181).retire(schema.SpaceService, 2, 2).retire(schema.SpaceMethod, 30, 35).
		retire(schema.SpaceType, 150, 150)
	// Spaces is spaces.
	Spaces = define("rookery.spaces", "1.0.0", "rookery.spaces on node rookery",
		"Spaces, the shared places rows, documents and entities live in, and the kinds apps contribute.")
	// Entities is entities by URI.
	Entities = define("rookery.entities", "1.0.0", "rookery.entities on node rookery",
		"The things apps register by URI so others can resolve, search, read and reference them.")
	// Documents is documents edited together.
	Documents = define("rookery.documents", "1.1.0", "rookery.documents on node rookery",
		"Documents, which are Markdown text: records, content as Markdown or plain text with its revision, edits at the revision they read, and saved versions.").
		retire(schema.SpaceType, 79, 80).retire(schema.SpaceType, 136, 138).retire(schema.SpaceType, 141, 142).retire(schema.SpaceType, 147, 147).
		retire(schema.SpaceMethod, 7, 7).retire(schema.SpaceMethod, 11, 11).
		retire(schema.SpaceSigil, 129, 129).retire(schema.SpaceSigil, 131, 131)
	// Issues is the issues of projects and teams.
	Issues = define("rookery.issues", "1.0.0", "rookery.issues on node rookery",
		"The issues of spaces with a key, such as projects and teams: numbered by the key, with workflow states from the space's settings, priorities, assignees, labels, estimates, due dates, cycles, sub-issues and relations, a manual order for boards, saved views, comments, activity, descriptions as documents, issue:// entities, notifications and a live watch.")
	// Messages is channels and conversations.
	Messages = define("rookery.messages", "1.0.0", "rookery.messages on node rookery",
		"Conversations people write in: channels of spaces, direct and group conversations, threads, edits, deletes, reactions, mentions that notify, read state and unread counts, attachments as blobs, retention, message:// entities, a conversation inbox stream and a live watch.")
	// Sources is repositories, change requests, statuses, actions and
	// timelines.
	Sources = define("rookery.sources", "1.0.0", "rookery.sources on node rookery",
		"What Rookery keeps about code, whichever provider holds it: repositories registered as a version-control facet and a locator, change requests, statuses any app sets, actions apps offer and people run, and a timeline of events. Workflows such as merge queues are apps built on these.")
	// Storage is stored values by key.
	Storage = define("rookery.storage", "1.0.0", "rookery.storage on node rookery",
		"Values by key with revisions, for a namespace's own state, globally, per space or per person.")
	// Settings is declared settings.
	Settings = define("rookery.settings", "1.0.0", "rookery.settings on node rookery",
		"Settings that apps and Rookery declare, resolving from the person, the space, the installation and the default.")
	// Blobs is files by id.
	Blobs = define("rookery.blobs", "1.0.0", "rookery.blobs on node rookery",
		"Files kept by id and hash, sent and read as byte streams.")
	// Events is events at most once.
	Events = define("rookery.events", "1.0.0", "rookery.events on node rookery",
		"Events delivered at most once to whoever listens now.")
	// Notify is people's inboxes.
	Notify = define("rookery.notify", "1.0.0", "rookery.notify on node rookery",
		"Notifications in a person's inbox, answers, preferences, and a stream of new ones.")
	// Users is people and groups.
	Users = define("rookery.users", "1.0.0", "rookery.users on node rookery",
		"The people who sign in, and the groups grants can name.")
	// Directory is Sparrow's directory interface, which the platform serves
	// from its people records as facet rookery.directory.
	Directory = Foreign(directoryiface.Interface(), "rookery.directory on node rookery",
		"The names, pictures and groups of the people and groups Rookery knows.")
)

// Platform returns the interfaces of the platform's facets, in the order
// of their reference; Access, Secrets, Jobs and Audit are Rookery's.
func Platform() []*Def {
	return []*Def{Apps, Data, Spaces, Entities, Documents, Issues, Messages, Sources, Storage, Settings,
		Blobs, Events, Notify, Users}
}
