## Summary

Describe what changed and why.

## Verification

List the checks you ran (for example `make check`, `make race`, `make sweep`,
or fuzz targets) and confirm any new regression test failed without the fix.

## Checklist

- [ ] Commits are signed off (`git commit -s`)
- [ ] `make check` passes (`fmt-check`, `vet`, `test`, `test-bench`, `docs-check`)
- [ ] Any algorithm behavior change bumps `AlgorithmVersion` / `EstimateVersion` and updates golden tests
