# Blobs {#blobs}

Files by id and SHA-256. The backend keeps what each blob is and whose; the
[blob store](#system.blob_store) keeps the bytes by their hash, so blobs with the same bytes
share them.

<term id="blob">
A file: its UUIDv7 id, its name of 1 to 255 bytes without `/` or NUL, its content type, its
size, the SHA-256 of its bytes, who put it, the app that put it, if any, and when.
</term>

<rule id="blob_size_limit" refs="system.server">
<must>refuse a blob larger than the server's limit, 256 MiB unless the operator sets another, before and while its bytes arrive</must>
</rule>

<rule id="blob_checked" refs="system.server">
<must>refuse a blob whose bytes don't match the size or the SHA-256 the caller gave, keeping nothing of it</must>
</rule>

<rule id="bytes_before_record" refs="system.blob_store">
<must>hold a blob's bytes, complete, under their hash before the write that records the [blob](#storage.blobs.blob) commits</must>
<then>nobody reads a blob whose bytes are missing or half written</then>
</rule>

<rule id="ranged_reads" refs="system.blob_store">
<must>read the bytes of a hash from an offset, for a length or to the end, and refuse an offset past the end as out of range</must>
</rule>

<rule id="bytes_shared" refs="system.blob_store">
<must>keep one copy of the bytes for every blob with the same hash, writing the same bytes again changing nothing</must>
</rule>

<rule id="delete_last_bytes" refs="system.server">
<must>delete a blob's record, then its bytes once no other blob's record has their hash, and never while a put of the same bytes waits to be recorded</must>
</rule>

<rule id="partial_bytes_swept" refs="system.blob_store">
<must>remove the bytes of a put that never completed after an hour</must>
</rule>

<rule id="blob_reads_checked" refs="system.server">
<must>answer a blob the caller may not read as [not found](#storage.backend.outcomes.not_found): it may read the blobs it put, an app those it put, the administrators any, and others as the app the blob is attached to allows</must>
</rule>

<rule id="rookery_blobs_blobs_methods" refs="system.server">
<must>offer each `Blobs` method of `rookery.blobs` as its declaration gives it: `delete` at `use` deletes a blob the caller put; `get` at `use` answers what a blob is: its size, type and hash; `put` at `use` keeps a blob from a byte stream; `read` at `use` answers a blob's bytes as a byte stream</must>
</rule>

## Byte store {#byte_store_contract}

<rule id="byte_store" refs="system.blob_store">
<must>reach the bytes only through a byte store: put them by their SHA-256, read a range, ask whether a hash exists, and delete them</must>
<then>the filesystem and an S3-compatible store serve the blobs the same way</then>
</rule>

<rule id="byte_store_kinds" refs="system.blob_store">
<must>offer a directory on the server's filesystem, the default, and an S3-compatible store such as AWS S3, MinIO or Garage</must>
</rule>

<rule id="put_verified" refs="system.blob_store">
<must>keep bytes only under the SHA-256 and size they have, and refuse bytes that don't match with nothing kept</must>
<then>a store never answers bytes under a hash that are not those bytes</then>
</rule>

<rule id="s3_bucket_checked" refs="system.blob_store">
<when>the byte store is S3-compatible</when>
<must>refuse to start when its bucket is missing or cannot be reached, saying which</must>
</rule>

<rule id="byte_store_shared" refs="system.blob_store">
<must>be shared by every server that shares the database</must>
<then>two servers reading one database find the same bytes, and the filesystem kind serves one instance alone</then>
</rule>

<rule id="byte_store_keys" refs="system.blob_store">
<must>read an S3-compatible store's access key and secret from files, never from `server.json` or a command line</must>
</rule>
