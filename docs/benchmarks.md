# Benchmarks

This scorecard records reproducible wall-time and peak-RSS measurements for the standalone `pathshape` CLI and library.

## Environment and method

- Measured with `CGO_ENABLED=0 go build ./cmd/pathshape` on a 4-vCPU Linux VM (`GOMAXPROCS=4`, Go 1.26.3, warm filesystem cache).
- Each configuration ran 3 times; the tables report the median wall time and median peak RSS (`ru_maxrss`).
- Wall times exclude upstream cloud API listing latency; they measure parsing, sampling, discovery, recount, and rendering of local TSV listings.

## 1,000,000 partitioned Parquet paths (65 MiB TSV)

Dataset: 10 dates (`dt=2026-01-01` .. `dt=2026-01-10`) × 10 hours (`hour=00` .. `hour=09`) × 10,000 shards (`part-00000.snappy.parquet` .. `part-09999.snappy.parquet`), 1,000,000 rows, 1 pattern covering 100% of files and bytes (`warehouse/dt={2026-01-01..2026-01-10 · 10 values}/hour={10 values}/part-{00000..09999}.snappy.parquet`).

| Mode | Command | Median wall time | Throughput | Median peak RSS |
| --- | --- | ---: | ---: | ---: |
| Two-pass exact (1 worker) | `pathshape lake_1m.tsv` | 3.43 s | ~290k paths/s | 73.9 MiB |
| Two-pass exact (4 workers) | `pathshape --workers 4 lake_1m.tsv` | 2.67 s | ~375k paths/s | 76.1 MiB |
| Saved rules (1 worker) | `pathshape --rules lake.rules.json lake_1m.tsv` | 0.91 s | ~1.1M paths/s | 10.4 MiB |
| Saved rules (4 workers) | `pathshape --rules lake.rules.json --workers 4 lake_1m.tsv` | 0.27 s | ~3.7M paths/s | 10.9 MiB |
| Stdin forced temp-file spill | `pathshape --buffer 0 < lake_1m.tsv` | 3.56 s | ~280k paths/s | 71.9 MiB |
| Single-pass estimate | `pathshape --estimate lake_1m.tsv` | 2.18 s | ~460k paths/s | 76.3 MiB |

## 40,000 immediate folders (1 file per folder, saved `--rules`)

Dataset: 40,000 distinct top-level directories (`dir_00000/file.dat` .. `dir_39999/file.dat`) in ascending, descending, and shuffled order. Exercises immediate-folder admission and the lazy max-heap eviction cap (`countedFolders = 4,096`) in [scanner.go](../scanner.go).

| Input order | 1 worker (median / RSS) | 4 workers (median / RSS) | Parallel speedup |
| --- | ---: | ---: | ---: |
| Ascending | 0.223 s / 31.5 MiB | 0.151 s / 27.1 MiB | 1.48× |
| Descending | 0.272 s / 31.2 MiB | 0.170 s / 27.5 MiB | 1.60× |
| Shuffled | 0.230 s / 31.3 MiB | 0.155 s / 29.5 MiB | 1.48× |

## Memory scaling notes

- **Sampling (`Sampler`):** Bounded by `InferenceSampleK` (`65,536` eligible paths plus up to `32` heavy slots), keeping discovery memory flat (~70–80 MiB RSS for 1M–10M structured paths).
- **Saved-rules replay (`--rules`):** Skips discovery and sampling completely (~10–11 MiB RSS on dense partitioned layouts).
- **Wide immediate-folder trees (`ScopeTally`):** Retains one record per distinct immediate child folder (`O(C)`), so peak RSS grows linearly with the number of distinct top-level folders (roughly ~30 MiB at 40k immediate folders; ~700 MiB at 1M immediate folders).
- **Numeric continuity bitmaps:** Each numeric capture allocates up to `1,024` × `4,096`-bit chunks (~560 KiB max per numeric field per active lane, ~450 MiB theoretical worst case for 50 rows × 16 numeric fields in one count).

## Reproducing locally

Run the built-in cliff, starvation, and subprocess RSS sweep via [pathshape-bench](../internal/cmd/pathshape-bench/main.go):

```bash
make sweep
```

Or generate and time the 1M-row partitioned Parquet listing directly:

```bash
go build -o /tmp/pathshape ./cmd/pathshape
python3 -c '
for d in range(1, 11):
    for h in range(10):
        for p in range(10000):
            print(f"1024\twarehouse/dt=2026-01-{d:02d}/hour={h:02d}/part-{p:05d}.snappy.parquet")
' > /tmp/lake_1m.tsv
/tmp/pathshape --emit-rules /tmp/lake.rules.json /tmp/lake_1m.tsv
/tmp/pathshape --rules /tmp/lake.rules.json --workers 4 /tmp/lake_1m.tsv
```
