# pathshape contributor and agent guide

Read this guide and [CONTRIBUTING.md](CONTRIBUTING.md) before changing pathshape.

## Architecture spine

pathshape is organized into four layers. Keep heuristic logic strictly inside Layer 2 and never let it compromise Layer 3's exact accounting:

1. **Lexical tokenizer** ([tokens.go](tokens.go)) — splits a single path segment into literal runs and fixed or provisional captures without inspecting siblings.
2. **Sibling corroboration and discovery** ([discover.go](discover.go), [token_reading.go](token_reading.go), [folders.go](folders.go), [learn.go](learn.go)) — evaluates sampled siblings together to decide which provisional captures actually vary (`prefixEvidence`, `codeEvidence`, `digitEvidence`, `idFamilies`, `withFolders`). Uncorroborated captures stay literal in the frozen rule.
3. **Exact recount and aggregation** ([rules.go](rules.go), [count.go](count.go)) — counts every eligible path against frozen `Rules` in deterministic `claimOrder`. Supports single-threaded recount and parallel caller-managed shards (`CountLane` + `ScopeTally.Merge`).
4. **Presentation and wire encoding** ([output.go](output.go), [render.go](render.go), [rules_json.go](rules_json.go)) — ranks rows, groups sidecar suffixes, escapes untrusted terminal text, renders tables, and encodes versioned JSON rules.

Read [docs/architecture.md](docs/architecture.md) for the full invariants and memory bounds.

## Correctness invariants

Never break these invariants:

- **One owner per file:** Every path matches at most one row (by `claimOrder`). `Matched + Outside == Total` in file count and known bytes for additive inventories.
- **Exact parity across execution paths:** `Compute`, `Learn` -> `Recount`, JSON-serialized `Rules` -> `Recount`, and sharded `CountLane` + `ScopeTally.Merge` must produce identical per-rule counts and known byte totals (subject to the documented 4,096-folder parallel route cap and `UnknownCount` gap-count bound in [docs/architecture.md](docs/architecture.md#exact-recount-and-field-evidence)). `TestDifferentialMatrix` enforces this.
- **Order independence:** `Sampler.Merge`, `Count.Fold`, `ScopeTally.Merge`, and corroboration rules must not depend on input or shard arrival order.
- **Bounded discovery and field state:** Never add an unbounded map or slice over raw keys or unique field values. (`ScopeTally` scales `O(C)` with distinct immediate folders; see [docs/architecture.md](docs/architecture.md#complexity-and-memory-bounds).)
- **Safe untrusted input:** Treat all paths and JSON `Rules` as untrusted. Reject malformed or unsupported rules during `json.Unmarshal`. Never follow symlinks or read inventoried file contents during directory walks in `cmd/pathshape`.
- **Versioning:** Bump `countVersion` (`AlgorithmVersion`) and `estimateVersion` (`EstimateVersion`) when a change alters learned rules or recount output on the same input. Bump `RulesFormat` only when the JSON wire schema changes incompatibly.

## Development posture

Build the smallest complete change. Prefer the Go standard library and existing code. Do not add third-party dependencies without maintainer agreement.

- Format Go with `gofmt`. Put `context.Context` first on blocking or I/O functions. Document exported identifiers and invariants.
- Write tests that fail without your fix and pass with it. When touching discovery or counting, check `TestLayoutFixtures`, `TestPinnedTables`, `TestDifferentialMatrix`, and `make sweep`.
- Only update golden files (`PATHSHAPE_UPDATE_TABLES=1`) after reviewing every changed table line by line.
- Keep `cmd/pathshape` thin and dependency-free beyond the Go standard library and root `pathshape`.

## Verification

Before opening a pull request, run:

```bash
make check        # gofmt, go vet, go test ./... (including docs link/spelling tests)
make race         # go test -race ./...
make build        # CGO_ENABLED=0 static CLI build
```

When modifying heuristics, field counting, or memory structures, also run:

```bash
make quality      # scores 36 labeled layouts (also run by make check; tolerance 0.005)
make sweep        # 35-case cliff, starvation, metamorphic & peak-RSS sweep
```

## Repository hygiene

- Write American English everywhere (prose, comments, identifiers, messages). `go test ./docs` fails on British spellings and broken links.
- Sign every commit with DCO (`git commit -s`). Do not add co-author lines.
- Preserve unrelated changes. Stage only your own files by explicit path. Keep build output (`bin/`) and local data out of Git.
