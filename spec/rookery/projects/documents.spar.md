# Documents and pages {#documents}

Documents on `rookery.documents` are content of any media type, with an id, a title and
metadata, attached to any entity. Documents attached to a [space](#projects.spaces.space) or to
another page form a tree of pages. A document is a row of the documents app's collection. Its
content and its search text are [blobs](#storage.blobs.blob) the documents app keeps.

<term id="document">
Content of any media type attached to an entity, with an id, a title, metadata, a preview text,
a search text, a revision and saved versions.
</term>

<term id="page">
A [document](#projects.documents.document) attached to a [space](#projects.spaces.space) or to
another page.
</term>

<term id="content">
A [document](#projects.documents.document)'s bytes and their media type, such as
`text/markdown`, `text/html`, `application/pdf` or `image/png`.
</term>

<term id="text_type" aliases={["text type"]}>
A media type whose [content](#projects.documents.content) is UTF-8 text: `text/markdown`,
`text/html` and every other `text/` type.
</term>

<term id="preview">
A short plain text that shows what a [document](#projects.documents.document) holds, for lists
and views that don't read its content.
</term>

<term id="search_text" aliases={["search text"]}>
The plain text a [document](#projects.documents.document) is found by.
</term>

<term id="metadata">
Values by name that apps and people attach to a [document](#projects.documents.document).
</term>

| Level on the document | Allows                                                    |
| --------------------- | --------------------------------------------------------- |
| `view`                | Reading content, texts and versions                       |
| `use`                 | Editing, describing, renaming, setting metadata, reordering, and saving or restoring versions |
| `manage`              | Deleting the document, and moving a page to another space |

<rule id="content_any_type" refs="system.server">
<must>keep a [document](#projects.documents.document)'s [content](#projects.documents.content) as a blob of the media type its writer gives, up to the blob size limit, and answer it as a byte stream from an offset and for a length</must>
</rule>

<rule id="text_available" refs="system.server">
<must>report on `get` whether the content may be read as text. Keep the result of the UTF-8 and size checks with the content as it is written, including when saving or restoring a version. For earlier content with no result, check the bytes only for a text type within the size limit</must>
</rule>

<rule id="content_as_text" refs="system.server">
<must>also take content as text of at most 1 MiB in place of a byte stream, and answer content of a [text type](#projects.documents.text_type) of at most 1 MiB as text, refusing other content with `failed_precondition`</must>
<rationale>the bridges to HTTP, JSON-RPC, gRPC and Connect carry no byte streams, and most documents people and agents write are short text</rationale>
</rule>

<rule id="texts_given_or_derived" refs="system.server">
<must>keep the [preview](#projects.documents.preview), of at most 4 KiB, and the [search text](#projects.documents.search_text), as a blob beside the content, that a writer gives with the content, and for content of a [text type](#projects.documents.text_type) derive whichever is missing: the search text as the text with its Markdown or HTML markup stripped, and the preview as its first 500 characters, cut at a word</must>
</rule>

<rule id="texts_follow_content" refs="system.server">
<must>drop the preview and search text of the content before when the content changes, unless the change gives new ones or they can be derived</must>
<then>a document's texts always describe its current content, and content of other types has none until someone gives them</then>
</rule>

<rule id="describe_at_revision" refs="system.server">
<must>set a document's preview or search text with `describe` only when the call names the document's current revision, and otherwise fail it with `aborted` and the current revision, changing nothing</must>
<then>a worker running anywhere can read a PDF's or an image's content and give its texts later, and never gives them to newer content</then>
<rationale>Rookery parses no PDFs, office files or images; jobs, plugins and agents that do can fill the texts in</rationale>
</rule>

<rule id="content_changed_event" refs="system.server">
<when>a document's content changes</when>
<must>send the event `rookery.documents.changed`, with the document's id, revision and media type, to those who may view its space, or to everyone when it has none</must>
<then>a worker that gives texts knows when to read; one that must reach every document keeps a job instead</then>
</rule>

<rule id="metadata_kept" refs="system.server">
<must>keep a document's [metadata](#projects.documents.metadata) as the values it is given, replaced whole by `update`, and refuse metadata of more than 64 KiB encoded</must>
</rule>

<rule id="edit_at_revision" refs="system.server">
<must>replace a document's content, with its media type and texts, with what an `edit` gives only when the call names the document's current revision, and otherwise fail it with `aborted` and the current revision, changing nothing</must>
<then>two people who edit the same document never overwrite each other's work unseen</then>
<rationale>documents are edited through calls, by people and agents alike; live merging served a browser editor alone</rationale>
</rule>

<rule id="versions_name_content" refs="system.server">
<must>save a version, when asked and before each restore, as a name with the content, media type, preview and search text the document has then, naming their bytes rather than copying them, and restore one by making them the document's again at a new revision</must>
</rule>

<rule id="document_access" refs="system.server">
<must>give each [document](#projects.documents.document) the grants of the entity it is attached to, letting `view` read, `use` edit, describe and rename, and `manage` delete it</must>
</rule>

<rule id="pages_tree" refs="system.server">
<must>treat only documents attached to a space or another [page](#projects.documents.page) as movable pages, keeping documents attached to other entities bound to their entity</must>
</rule>

<rule id="page_order" refs="system.server">
<must>order documents attached to the same parent manually by rank, placing each new document last and letting callers place a document before, after or between siblings without rewriting sibling documents</must>
</rule>

<rule id="moving_pages" refs="system.server">
<must>refuse to move a [page](#projects.documents.page) under itself or any of its descendants, require `use` on the page and `use` on the new parent to move within the same space, require `manage` on the page and `use` on the new parent to move to another space, update the moved page to inherit its new parent's grants, and move all of its subpages with it when it moves to another space</must>
</rule>

<rule id="document_index" refs="system.server">
<must>register every [document](#projects.documents.document) in the entity index with its title, space, parent and [search text](#projects.documents.search_text), as much of it as the index holds, and for `text/markdown` content its entity mentions as references, so search finds documents by their words and referenced entities list mentioning documents as backlinks</must>
</rule>

<rule id="mentions_notify" refs="system.server">
<when>a `text/markdown` [document](#projects.documents.document) gains a mention of a person</when>
<must>notify that person once in the documents service, not in each app</must>
</rule>

<rule id="row_content_moved" refs="system.server">
<when>the server opens a store whose documents or versions still hold their content in their rows</when>
<must>move that content into blobs as `text/markdown`, once, with its preview and search text derived, keeping every document's revision and every version</must>
</rule>

<term id="document_file" aliases={["page as a file"]}>
A [page](#projects.documents.page) as a file of `rookery.documents.files`: named by its title, with `.md` after it where its media type is `text/markdown`, and as the title is for any other type. A page with pages attached to it, or one a client made as a folder, is also a folder of its title, which holds them.
</term>

<rule id="documents_as_files" refs="system.server">
<must>serve the pages of the spaces a caller may view as the facet `rookery.documents.files`, which implements `sparrow.files`: `/` is a folder of those spaces by slug, a space's folder holds its pages in the order of their names, and a page is a [file](#projects.documents.document_file) whose bytes are its content, whose size is its size and whose time of change is its last edit</must>
<then>an editor opens a project's pages as a folder, edits them and saves them, and a space's `files_path`, `/` and its slug, is the folder to open</then>
</rule>

<rule id="file_names" refs="system.server">
<must>name each page in its folder by its title, with a `/` in it shown as `∕` and an empty title, `.` or `..` as `Untitled`, and where pages in one folder would have the same name give each after the first, in the order they were made, ` (2)`, ` (3)` and so on before its extension, so a name leads to one page and the same page keeps its name until a page before it goes</must>
</rule>

<rule id="file_revisions" refs="system.server">
<must>answer a page file's stat and successful writes with a revision token that identifies both the page and its content revision. A write carrying that token must still have use on that page at that path. Check again once the bytes have arrived, including when a change to the record makes the write start again. Abort the write if the token no longer matches, even when another page has taken its place. Never create a page on a checked write</must>
</rule>

<rule id="file_writes" refs="system.server">
<must>make a page at the end of the folder, with the title and media type its file name gives (`text/markdown` for `.md`, the type of the extension for others, `application/octet-stream` where there is none), when an unchecked `write` names a file that is not there, replace the content of the page a file is at the revision it was at when the call began, failing with `aborted` where it moved, and make a page as `inode/directory`, with no content, for `makeDirectory`, with no folder made that the call did not name</must>
<then>a client makes the folders of a file from the top before it writes it, and two people who save one page never overwrite each other unseen</then>
</rule>

<rule id="file_levels" refs="system.server">
<must>answer `stat`, `list`, `read` and `watch` of a page that the caller may view, and `write`, `makeDirectory` and `rename` that need `use`, and `delete` that needs `manage`, on the page or, where it is made, on the folder it is made in, failing a path of a page the caller may not view with `not_found` and one they may view without the level with `permission_denied`</must>
</rule>

<rule id="file_renames" refs="system.server">
<must>rename a page by changing its title, and move it between folders of one space as `update` does, keeping its media type: a file named for another type, a move to another space, a page over one that is there, and a folder over what is there are refused with `failed_precondition`, and a folder is deleted only with `recursive`, with every page under it</must>
</rule>

<rule id="file_watch" refs="system.server">
<must>tell with `watch` of a space's folder each page that is made, edited, renamed, moved or deleted in it, as the callers' reads see it, no later than a second after the change is committed</must>
</rule>

<rule id="rookery_documents_documents_methods" refs="system.server">
<must>offer each `Documents` method of `rookery.documents` as its declaration gives it: `create` at `use` makes a document attached to an entity; `delete` at `use` deletes a document; `describe` at `use` sets a document's preview or search text at the revision it names; `edit` at `use` replaces a document's content at the revision it names; `get` at `use` answers a document's record and the caller's level on it; `list` at `use` answers the documents attached to an entity, in their order; `read` at `use` answers a document's content or search text as a byte stream, with its revision; `read_text` at `use` answers a document's content or search text as text, with its revision; `restore` at `use` makes a saved version the document's content again, saving the content before it as a version; `save_version` at `use` saves the document's content now as a named version; `update` at `use` changes a document's title, metadata or place; `versions` at `use` answers a document's saved versions, newest first</must>
</rule>
