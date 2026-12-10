# Documents and pages {#documents}

Documents on `rookery.documents` are Markdown text attached to any entity, and documents
attached to a [space](#projects.spaces.space) or to another page form a tree of pages. A
document is a row of the documents app's collection, with its content in the row.

<term id="document">
A Markdown text attached to an entity, with a title, a revision and saved versions.
</term>

<term id="page">
A [document](#projects.documents.document) attached to a [space](#projects.spaces.space) or to
another page.
</term>

| Level on the document | Allows                                                    |
| --------------------- | --------------------------------------------------------- |
| `view`                | Reading content and versions                              |
| `use`                 | Editing, renaming, reordering, and saving or restoring versions |
| `manage`              | Deleting the document, and moving a page to another space |

<rule id="markdown_content" refs="system.server">
<must>keep a [document](#projects.documents.document)'s content as CommonMark text in its row, of at most 1 MiB, and answer it as Markdown or as plain text</must>
</rule>

<rule id="edit_at_revision" refs="system.server">
<must>replace a document's content with the text an `edit` gives only when the call names the document's current revision, and otherwise fail it with `aborted` and the current revision, changing nothing</must>
<then>two people who edit the same document never overwrite each other's work unseen</then>
<rationale>documents are edited through calls, by people and agents alike; live merging served a browser editor alone</rationale>
</rule>

<rule id="versions_are_copies" refs="system.server">
<must>save a version as a copy of the content with a name, when asked and before each restore, and restore one by making its content the document's again</must>
</rule>

<rule id="document_access" refs="system.server">
<must>give each [document](#projects.documents.document) the grants of the entity it is attached to, letting `view` read, `use` edit and rename, and `manage` delete it</must>
</rule>

<rule id="pages_tree" refs="system.server">
<must>treat only documents attached to a space or another [page](#projects.documents.page) as movable pages, keeping documents attached to other entities, such as an issue's description, bound to their entity</must>
</rule>

<rule id="page_order" refs="system.server">
<must>order documents attached to the same parent manually by rank, placing each new document last and letting callers place a document before, after or between siblings without rewriting sibling documents</must>
</rule>

<rule id="moving_pages" refs="system.server">
<must>refuse to move a [page](#projects.documents.page) under itself or any of its descendants, require `use` on the page and `use` on the new parent to move within the same space, require `manage` on the page and `use` on the new parent to move to another space, update the moved page to inherit its new parent's grants, and move all of its subpages with it when it moves to another space</must>
</rule>

<rule id="document_index" refs="system.server">
<must>register every [document](#projects.documents.document) in the entity index with its title, space, parent, plain text and entity mentions as references so search finds documents by their words and referenced entities list mentioning documents as backlinks</must>
</rule>

<rule id="mentions_notify" refs="system.server">
<when>a [document](#projects.documents.document) gains a mention of a person</when>
<must>notify that person once in the documents service, not in each app</must>
</rule>

<rule id="rookery_documents_documents_methods" refs="system.server">
<must>offer each `Documents` method of `rookery.documents` as its declaration gives it: `create` at `use` makes a document attached to an entity; `delete` at `use` deletes a document; `edit` at `use` replaces a document's content at the revision it names; `get` at `use` answers a document's record and the caller's level on it; `list` at `use` answers the documents attached to an entity, in their order; `read` at `use` answers a document's content and revision, as Markdown or text; `restore` at `use` makes a saved version the document's content again, saving the content before it as a version; `save_version` at `use` saves the document's content now as a named version; `update` at `use` changes a document's title or place; `versions` at `use` answers a document's saved versions, newest first</must>
</rule>
