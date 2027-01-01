---
title: Contributing
section: More
order: 2
description: How to contribute
---

# Contributing

Please report bugs and feature request to <https://github.com/digineo/texd/issues>.

Pull requests are welcome, even minor ones for typo fixes. Before you start on a larger feature,
please create a proposal (in form of an issue) first.

## Development Environment

To get started on the code base, you'll need the following:

- The [Go SDK](https://go.dev/dl). Using the most recent version is a good choice.
- Git (any recent version should do).
- GNU Make (optional, but highly recommended).
- Some form of TeX distribution, if you want to try to work on the compiler integration parts.

  This can either be a locally installed [TeXLive distribution](https://tug.org/texlive/),
  or a locally available TeX Docker image (for example [texlive/texlive:latest](https://hub.docker.com/r/texlive/texlive);
  obviously you also need [Docker](https://docker.com/))

To acquire a copy of the source code, run:

```console
$ git clone https://github.com/digineo/texd
```

Then `cd` into the `texd` directory. From there, you can use `make` to build, lint, and test
the source code:

```console
$ make build      # creates a local texd binary
$ make test       # runs test suite
$ make lint       # lints the Go sources
$ make run-local  # builds and starts a local version
```

Run `make help` (or just `make`) to get a list of targets.

## Testing the S3 reference store with Garage

The default suite uses a local HTTP test server. To exercise the S3 adapter against
[Garage](https://garagehq.deuxfleurs.fr/download/) (tested with 2.6.0), start a disposable
single node from the repository root in one terminal. The fixture uses test credentials,
binds to loopback only and stores its files in a fresh temporary directory.

```sh
export GARAGE_CONFIG_FILE="$PWD/testdata/integration/garage.toml"
export GARAGE_DEFAULT_ACCESS_KEY="GK$(printf '%032d' 0)"
export GARAGE_DEFAULT_SECRET_KEY="$(printf '%064d' 0)"
export GARAGE_DEFAULT_BUCKET=assets
cd "$(mktemp -d)" && garage server --single-node --default-bucket
```

Once Garage is ready, run the following from the repository root in another terminal.

```sh
TEXD_TEST_GARAGE=1 go test -count=1 -v -run '^TestGarage$' ./refstore/s3
```

The test writes to the local `assets` bucket on port 3900 and checks that a second
instance can retrieve the same data while a different prefix stays isolated.
