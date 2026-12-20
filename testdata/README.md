# Test fixtures

This directory contains regression fixtures for pathshape's discovery, recount, and table renderer:

- `inputs/` — compressed path listings (`*.tsv.gz`) and reference summaries (`*.json.gz`) derived from public scientific datasets (1000 Genomes Project, OpenNeuro BIDS ds000224, and CMIP6). See [NOTICE](../NOTICE) for dataset licenses and attributions.
- `tables/` — golden terminal tables replayed by `TestPinnedTables` in [golden_test.go](../golden_test.go).
- `layouts/` — deterministic synthetic listings (`*.tsv`) and golden tables (`*.txt`) covering specific structural layouts, replayed by `TestLayoutFixtures` in [layout_fixtures_test.go](../layout_fixtures_test.go).

All fixtures contain path strings and byte sizes only, with no file contents, credentials, or private user paths.
