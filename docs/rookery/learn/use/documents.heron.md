# Documents and pages {#documents}

A document is Markdown text that people edit through calls. Each one is attached to an entity, its parent, whose grants it inherits. Its owner is who made it.

| Level on the document | Can |
| --- | --- |
| view | Read it and its versions |
| use | Edit it, rename it and move it |
| manage | Delete it, and move a page to another space |

Documents and their pages are rows of the documents app, on `rookery.documents`.

## Pages {#pages}

A page is a document attached to a space or to another page, so pages make a tree in each space. Other documents, such as an issue's description, belong to the entity they're attached to.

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

Each document is an entity, `document://<id>`, with its title, space, parent and plain text. `Entities.search` with the scheme `document` finds documents by their words. A mention in a document, a link to an entity such as `[Ada](user://<id>)` or `[ROOK-12](issue://ROOK-12)`, is a reference, so `Entities.references` toward an entity lists the documents that mention it. A person who is newly mentioned gets a notification of the kind `rookery.mention`.

## Markdown {#markdown}

A document is CommonMark text, up to 1 MiB. `Documents.read` gives it as Markdown or plain text, with its revision, and `Documents.edit` replaces it, naming the revision it read: when someone changed it since, the edit fails with `aborted` and the current revision, and changes nothing. Read again, merge, and edit at the new revision. Blocks are written as:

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
