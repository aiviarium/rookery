# Documents and pages {#documents}

A document is content of any media type, such as Markdown, HTML, a PDF or an image, that people and workers change through calls. Each one is attached to an entity, its parent, whose grants it inherits. Its owner is who made it.

| Level on the document | Can |
| --- | --- |
| view | Read it and its versions |
| use | Edit it, describe it, rename it and move it |
| manage | Delete it, and move a page to another space |

Documents and their pages are on `rookery.documents`. Their content is kept as blobs.

## Pages {#pages}

A page is a document attached to a space or to another page, so pages make a tree in each space. Other documents belong to the entity they're attached to.

`Documents.list` gives the documents attached to an entity in their order. Each has a `rank`, a string that sorts byte by byte. A new document goes last.

`Documents.update` changes a title, and moves a document:

| Field | Does |
| --- | --- |
| `after`, `before` | Puts it right after one document of the same parent, right before one, or between the two |
| `parent` | Moves a page to another space or page, last there unless `after` or `before` says where |

A move writes the moved document alone, whatever the length of the list. A page can't move under itself or a page under it.

| To | Needs |
| --- | --- |
| Reorder | Use on the document |
| Move to a page or space in the same space | Use on the page, and use on the new parent |
| Move to another space | Manage on the page, and use on the new parent |

A page that moves takes its new parent's grants. When it goes to another space, the pages under it go too.

## Search and backlinks {#search_and_backlinks}

Each document is an entity, `document://<id>`, with its title, space, parent and plain text. `Entities.search` with the scheme `document` finds documents by their words. A mention in a document, a link to an entity such as `[Ada](user://<id>)` or `[the plan](document://<id>)`, is a reference, so `Entities.references` toward an entity lists the documents that mention it. A person who is newly mentioned gets a notification of the kind `rookery.mention`.

## Content {#content}

A document has a media type, which defaults to `text/markdown`, and content of up to the blob size limit. `Documents.read` answers the content as a byte stream, from an offset and for a length, with its revision. `Documents.read_text` answers it as text when it is text of at most 1 MiB, and fails with `failed_precondition` for other content. `Documents.create` and `Documents.edit` take content as text of at most 1 MiB, or as a byte stream.

`Documents.edit` replaces the content and names the revision it read. When someone changed the document since, the edit fails with `aborted` and the current revision, and changes nothing. Read again, merge, and edit at the new revision. Changing a document's title or metadata with `Documents.update` leaves its revision as it is. Metadata is values by name, of at most 64 KiB, which an update replaces whole.

Every change to the content sends the event `rookery.documents.changed`, with the document's id, revision and media type, to those who can view its space.

## Previews and search text {#texts}

A document has a preview, of at most 4 KiB, that shows what it holds, and a search text that finds it. Writers can give both with the content. For text content, Rookery derives what is missing: the search text is the text without its Markdown or HTML markup, and the preview is its first 500 characters, cut at a word. Content of other types has no texts until someone gives them.

A worker that can read a PDF or an image gives the texts later with `Documents.describe`, naming the revision it read. At any other revision the call fails with `aborted`, so a worker never describes newer content.

## Markdown {#markdown}

Mentions and backlinks work for `text/markdown` content. Blocks are written as:

| Block | Markdown |
| --- | --- |
| Mention | A link to an entity's URI |
| Callout | A GitHub alert, `> [!NOTE]`, `[!TIP]`, `[!WARNING]` or `[!CAUTION]` |
| Task list | `- [ ]` and `- [x]` |
| Table | A GitHub table, with the first row as its header |
| Toggle | `<details>`, with its first line as `<summary>` |

A toggle folds the blocks after its first line:

```md
<details>
<summary>Why we pin the package version</summary>

The tasks depend on how it behaves.

</details>
```
