# Contributing

Thank you for helping with Pathshape. Read [AGENTS.md](AGENTS.md) and [docs/architecture.md](docs/architecture.md) before changing the engine.

## Build

Use Go 1.26.3 or newer. `make build` produces a static binary with `CGO_ENABLED=0`.

```bash
git clone https://github.com/varveio/pathshape
cd pathshape
make build
./bin/pathshape --version
```

On Windows (PowerShell):

```powershell
$env:CGO_ENABLED = '0'
go build -trimpath -o pathshape.exe ./cmd/pathshape
.\pathshape.exe --version
```

## Test

Run these checks before opening a pull request:

```bash
make check    # gofmt check, go vet, go test ./...
make race     # go test -race ./...
```

For changes that touch discovery heuristics, field counting, or memory bounds, also run the cliff and peak-RSS sweep:

```bash
make sweep
```

See [docs/testing.md](docs/testing.md) for fuzzing, regenerating golden tables, and running the differential matrix.

## Sending a change

- Report a security vulnerability privately, as [SECURITY.md](SECURITY.md) says, never in a public issue or pull request.
- For anything larger than a small bug fix, open an issue first so the behavior and scope are agreed before implementation.
- Open a pull request against `main` with one clear purpose.
- Add the smallest test that fails without your fix and passes with it.
- Format Go with `gofmt` and follow standard Go idiom.
- Write American English in code, comments, tests, and documentation (`go test ./docs` checks spelling and links).
- Do not add a new dependency without agreeing it in an issue first. The library keeps a single external dependency (`golang.org/x/text`).
- Do not commit credentials, private listings, real user paths, or build artifacts (`bin/`).

## Sign your commits

Pathshape accepts contributions under the [Developer Certificate of Origin](https://developercertificate.org/).
Add a `Signed-off-by` line to every commit. It certifies that you wrote the change, or otherwise have the right to submit it under the project's license.

```text
Signed-off-by: Your Name <your.email@example.com>
```

Git adds this line when you commit with `-s`:

```bash
git commit -s -m "Describe the change"
```

The sign-off must match the commit's author.

## License

Pathshape is licensed under the [Apache License 2.0](LICENSE). As section 5 of that license says, a contribution you intentionally submit for inclusion is under the same license, without additional terms or conditions.
