# Installation

`pathshape` is pre-1.0; flags, JSON fields, and Go APIs may change between minor releases.

## Homebrew (macOS and Linux)

```bash
brew install varveio/tap/pathshape
```

## Python and CLI (Linux, macOS, Windows)

Platform wheels bundle the released `pathshape` executable with zero third-party Python dependencies (Python 3.9+):

```bash
pip install pathshape
```

Or run the CLI without installing it globally using `uvx`:

```bash
uvx pathshape /path/to/data
```

See [Python guide](python.md) for the Python API (`pathshape.summarize`, `pathshape.summarize_dir`) and binary resolution rules.

## Prebuilt release archives

Static binaries for Linux, macOS, and Windows (`amd64` and `arm64`) are published on [GitHub Releases](https://github.com/varveio/pathshape/releases) alongside `SHA256SUMS`.

- macOS executables are signed and Apple-notarized.
- Windows executables carry an Authenticode signature.
- Linux executables are not code-signed; verify the release archive with its GitHub Artifact Attestation (see [RELEASING.md](../RELEASING.md#verify-public-downloads)).
- Release archives and `SHA256SUMS` include GitHub Artifact Attestations.

## From source (Go 1.26.3+)

Install the CLI:

```bash
CGO_ENABLED=0 go install github.com/varveio/pathshape/cmd/pathshape@latest
```

Add the Go library to a module:

```bash
go get github.com/varveio/pathshape
```

See [Go library guide](library.md) for embedding `pathshape` in Go programs.
