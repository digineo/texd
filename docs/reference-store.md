---
title: Reference Store
section: Features
order: 1
description: Cache and reuse assets
---

# Reference Store

texd has the ability to reuse previously sent material. This allows you to reduce the amount
of data you need to transmit with each render request. Here is a back-of-the-envelope calculation:

- If you want to generate 1000 documents, each including a font with 400 kB in size, and a logo
  file with 100 kB in size, you will need to transmit 500 MB of the same two files in total.
- If you can reuse those two assets, you would only need to transmit them once, and use a reference
  hash for each subsequent request. The total then reduces 1×500 kB (complete assets for the first
  request) + 999×100 Byte (50 Byte per reference hash for subsequent requests) = 599.9 kB.

The feature in texd parlance is called "reference store", and you may think of it as a cache. It
saves files server-side (e.g. on disk) and retrieves them on-demand, if you request such a file
reference.

A reference hash is simply the Base64-encoded SHA256 checksum of the file contents, prefixed with
"sha256:". (Canonically, we use the URL-safe alphabet without padding for the Base64 encoder, but
texd also accepts the standard alphabet, and padding characters are ignored in both cases.)

To *use* a file reference, you need to set a special content type in the request, and include the
reference hash instead of the file contents. The content type must be `application/x.texd; ref=use`.

The resulting HTTP request should then look something like this:

```http
POST /render HTTP/1.1
Content-Type: multipart/form-data; boundary=boundary

--boundary
Content-Disposition: form-data; name=input.tex; filename=input.tex
Content-Type: application/octet-stream

[content of input.tex omitted]
--boundary
Content-Disposition: form-data; name=logo.pdf; filename=logo.pdf
Content-Type: application/x.texd; ref=use

sha256:p5w-x0VQUh2kXyYbbv1ubkc-oZ0z7aZYNjSKVVzaZuo=
--boundary--
```

For unknown reference hashes, texd will respond with an error, and list all unknown references:

```http
HTTP/1.1 422 Unprocessable Entity
Content-Type: application/json

{
  "category": "reference",
  "error": "unknown file references",
  "reference": [
    "sha256:p5w-x0VQUh2kXyYbbv1ubkc-oZ0z7aZYNjSKVVzaZuo="
  ]
}
```

In such a case, you can repeat your HTTP request, and change the `ref=use` to `ref=store` for
matching documents:

```http
POST /render HTTP/1.1
Content-Type: multipart/form-data; boundary=boundary

--boundary
Content-Disposition: form-data; name=input.tex; filename=input.tex
Content-Type: application/octet-stream

[content of input.tex omitted]
--boundary
Content-Disposition: form-data; name=logo.pdf; filename=logo.pdf
Content-Type: application/x.texd; ref=store

[content of logo.pdf omitted]
--boundary--
```

## Server configuration

By default, the reference store is not enabled. You must enable it explicitly, by providing
a command line flag. Assuming you have a local directory `./refs`, you instruct texd to use
this directory for references:

```console
$ texd --reference-store=dir://./refs
```

The actual syntax is `--reference-store=DSN`, where storage adapters are identified through and
configured with a DSN (*data source name*, a URL). Currently there are only a handful of implementations:

1. The `dir://` adapter ([docs][docs-dir]), which stores reference files on disk in a specified
   directory. Coincidentally, this adapter also provides an in-memory adapter (`memory://`),
   courtesy of the [spf13/afero][afero] package.

2. The `memcached://` adapter ([docs][docs-memcached]), which stores, you may have guessed it,
   reference files in a [Memcached][memcached] instance or cluster.

3. The `nop://` adapter ([docs][docs-nop]), which―for completeness―implements a
   no-op store (i.e. attempts to store reference file into is, or load files from it fail silently).
   This adapter is used as fallback if you don't configure any other adapter.

4. The `s3://` adapter ([docs][docs-s3]) shares references across texd instances
   using Amazon S3 or an S3-compatible object store.

[docs-dir]: https://pkg.go.dev/github.com/digineo/texd/refstore/dir
[afero]: https://github.com/spf13/afero
[docs-memcached]: https://pkg.go.dev/github.com/digineo/texd/refstore/memcached
[memcached]: https://memcached.org/
[docs-nop]: https://pkg.go.dev/github.com/digineo/texd/refstore/nop
[docs-s3]: https://pkg.go.dev/github.com/digineo/texd/refstore/s3

### Shared S3 storage

Create a private bucket and configure every instance with the same bucket, prefix and region.
For example, to store references in the `assets` bucket under `team/fonts/`:

```console
$ texd --reference-store='s3://assets/team/fonts?region=eu-west-1'
```

The prefix defaults to `texd/`. Each object key ends in the URL-safe reference hash
without the `sha256:` marker. The AWS SDK reads the region from its configuration
unless `region` is set in the DSN, falling back to `us-east-1`.

For an S3-compatible server, specify its HTTP or HTTPS `endpoint` and signing region.
Custom endpoints use path-style requests. For example, with a local Garage server:

```console
$ texd --reference-store='s3://assets?region=garage&endpoint=http://127.0.0.1:3900'
```

Use the [AWS SDK credential chain](https://docs.aws.amazon.com/sdk-for-go/v2/developer-guide/configure-gosdk.html)
(e.g. `AWS_ACCESS_KEY_ID` and `AWS_SECRET_ACCESS_KEY`). Keep credentials out of the DSN.
Grant read and write access to the prefix. On Amazon S3, the `s3:ListBucket` permission
also lets S3 report missing objects as 404 instead of 403. texd treats access errors
as failures and only asks clients to resubmit references for missing keys.

## Data retention

texd supports three different retention policies:

1. `keep` (or `none`) will keep all file references forever. This is the default setting.
2. `purge-on-start` (or just `purge`) will delete file references once on startup.
3. `access` will keep an access list with LRU semantics, and delete file references, either if
   a max. number of items is reached, or if the total size of items exceeds a threshold, or both.

To select a specific retention policy, use the `--retention-policy` CLI flag:

```console
$ texd --reference-store=dir://./refs --retention-policy=purge
```

To configure the access list (`--retention-policy=access`), you can adjust the quota to your needs:

```
$ texd --reference-store=dir://./refs \
    --retention-policy=access \
    --rp-access-items=1000 \
    --rp-access-size=100MB
```

Notes:

- The default quota for the max. number of items (`--rp-access-items`) is 1000.
- The default quota for the max. total file size (`--rp-access-size`) is 100MB.
- Total file size is measured in bytes, common suffixes (100KB, 2MiB, 1.3GB) work as expected.
- To disable either limit, set the value to 0 (e.g. `--rp-access-items=0`).
- It is an error to disable both limits (in this case just use `--retention-policy=keep`).
- The `dir://` and `memory://` adapters support local retention policies.
  The `memcached://` adapter delegates retention to the Memcached server.
- For `s3://`, leave the policy at `keep` and configure expiration with a bucket lifecycle
  rule for the chosen prefix. A single instance cannot track access across all instances,
  so texd rejects `purge-on-start` and `access` for shared storage. It never deletes objects.
