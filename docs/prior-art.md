# Prior art and related work

In its default two-pass mode, pathshape summarizes slash-delimited path listings and optional file sizes into a small set of layout patterns, with exact file counts, known byte totals, and explicit accounting for everything outside the selected rows.

Several established techniques address parts of this problem. The systems below illustrate different approaches to learning patterns, grouping datasets, and reducing large inventories to a smaller description.

## Related systems

| System | What it learns or summarizes | Connection to pathshape |
| --- | --- | --- |
| [Path Pattern Finder](https://path-pattern-finder.github.io/), [PolusAI `filepattern`](https://github.com/PolusAI/filepattern), [MLZero](https://papers.neurips.cc/paper_files/paper/2025/file/63ed15a46a143ff57484b38cd6b85d91-Paper-Conference.pdf#page=36) | Path Pattern Finder reports nested templates, frequencies, and numeric ranges. `filepattern` infers patterns and extracts filename metadata. MLZero groups files by directory names and extensions for agent perception. | Extract variable fields or wildcard directory levels from paths |
| [Forest](https://natefoster.org/papers/forest-icfp11.pdf#page=10), [Draining the Data Swamp](https://www.blaseur.com/papers/hilda18.pdf) | Forest generates an initial filestore description from an existing directory tree. Draining the Data Swamp clusters file paths by approximate Jaccard similarity (MinHash/LSH) and compares clusters against directories. | Derive structural descriptions or path-based groupings directly from filesystems |
| [Drain](https://pinjiahe.github.io/files/pdf/research/ICWS17.pdf) ([Drain3](https://github.com/logpai/Drain3)), [Spell](https://ieeexplore.ieee.org/abstract/document/7837916), [LogMine](https://www.cs.unm.edu/~hamooni/papers/logmine/logmine.pdf), [LILAC](https://2024.esec-fse.org/details/fse-2024-research-papers/13/LILAC-Log-Parsing-using-LLMs-with-Adaptive-Parsing-Cache) | Recurring templates in log messages | Separate constant text from variable fields across large text streams |
| [FlashProfile](https://www.cs.ucla.edu/~todd/research/oopsla18.pdf), [LearnPADS](https://pads.cs.tufts.edu/papers/sigmod08.pdf), [AutoPattern](https://arxiv.org/abs/2408.03005), [`grex`](https://github.com/pemistahl/grex) | Syntactic profiles, structured data descriptions, string validation patterns, and regular expressions from examples | Infer compact structural descriptions from sampled strings |
| [DustBuster](https://archives.iw3c2.org/www2007/papers/paper194.pdf), [`optimiweb/clusterpath`](https://optimi.com/en/docs/clusterpath) | URL rewrite rules and path normalization templates | Group structurally related paths and support two-pass replay (`clusterpath`) |
| [`fileseq`](https://github.com/justinfx/fileseq) ([`gofileseq`](https://github.com/justinfx/gofileseq)), [`pyseq`](https://github.com/rsgalloway/pyseq), [`clique`](https://clique.readthedocs.io/en/stable/tutorial.html) | Numbered file sequences, frame ranges, and remainders | Collapse changing numeric components across sibling filenames |
| [Smart Drill-Down](https://www.vldb.org/pvldb/vol8/p1928-joglekar.pdf), [Discovering Top-*k* Relevant and Diversified Rules](https://doi.org/10.1145/3677131) | Diverse wildcard or top-*k* rules over relational tuples | Select a compact, relevant, and diverse summary under a display row budget |
| [Google Goods](https://research.google.com/pubs/archive/45390.pdf), [Microsoft Purview Resource Sets](https://learn.microsoft.com/en-us/purview/data-map-resource-sets), [AWS Glue crawlers](https://docs.aws.amazon.com/glue/latest/dg/aws-glue-programming-etl-partitions.html), [LinkAhead](https://www.mdpi.com/2306-5729/9/2/24) | Logical datasets, partition schemas, and regex-based hierarchical mappings into semantic data models | Abstract timestamps, versions, partitions, and directory hierarchies inside catalogs |
| [GNU `du`](https://www.gnu.org/software/coreutils/manual/html_node/du-invocation.html), [`ncdu`](https://dev.yorhel.nl/ncdu/man/2_0), [`dust`](https://github.com/bootandy/dust), [`treesum`](https://pypi.org/project/treesum/), [Icicle](https://arxiv.org/abs/2604.10295) | Disk usage by directory or file type, weighted tree expansion (`treesum`), and scalable HPC filesystem metadata indexing (`Icicle`) | Show where files and bytes accumulate across directory hierarchies |

In log parsing, [Loghub-2.0](https://2024.issta.org/details/issta-2024-papers/19/A-Large-Scale-Evaluation-for-Log-Parsing-Techniques-How-Far-Are-We-) (Jiang et al., ISSTA 2024) established a large-scale benchmark for evaluating template accuracy across millions of lines. pathshape checks that totals balance and pins the layouts it reports for a set of fixtures. That detects change; it does not measure how close a layout is to one a person would choose.

## How pathshape compares to each family

### Direct path-template tools (`Path Pattern Finder`, `filepattern`, `MLZero`)

[Path Pattern Finder](https://path-pattern-finder.github.io/) infers constant and variable components across nested directory paths, prints example values and frequencies, and extracts numeric ranges. [PolusAI `filepattern`](https://github.com/PolusAI/filepattern) extracts structured metadata from filename patterns and supports automatic pattern inference for microscopy and scientific datasets. [MLZero](https://papers.neurips.cc/paper_files/paper/2025/file/63ed15a46a143ff57484b38cd6b85d91-Paper-Conference.pdf#page=36) (NeurIPS 2025, Appendix B.1.1) groups files by directory-level names and extensions, wildcarding levels whose distinct name count exceeds a threshold (five by default) to aid dataset perception.

pathshape scans the listing to build a bounded discovery sample. It models repeated folder trees, ranks layouts by file count and bytes, and recounts the full listing against frozen rules.

### Filesystem descriptions and path-similarity clustering (`Forest`, `Draining the Data Swamp`)

[Forest](https://natefoster.org/papers/forest-icfp11.pdf#page=10) (Fisher et al., ICFP 2011, §5.5) generates an initial filestore description directly from an existing directory hierarchy and discusses width- and depth-based generalization as possible extensions. [Draining the Data Swamp](https://www.blaseur.com/papers/hilda18.pdf) (Brackenbury et al., HILDA 2018) clusters scientific archive paths using MinHash and locality-sensitive hashing for approximate Jaccard similarity and compares the resulting clusters with directory organization.

pathshape focuses on inferring explicit, human-readable filename and repeated-folder rules from path listings alone and establishing exact, exclusive file and byte accounting against those frozen rules.

### Log template miners (Drain, Spell, LogMine, LILAC)

[Drain](https://pinjiahe.github.io/files/pdf/research/ICWS17.pdf) (He et al., ICWS 2017) uses a fixed-depth parse tree over log messages. [Drain3](https://github.com/logpai/Drain3) adds configurable delimiters and an inference mode that matches against frozen clusters.

[Spell](https://ieeexplore.ieee.org/abstract/document/7837916) (Du and Li, ICDM 2016) uses streaming longest-common-subsequence matching. [LogMine](https://www.cs.unm.edu/~hamooni/papers/logmine/logmine.pdf) (Hamooni et al.) builds multi-level log pattern hierarchies. [LILAC](https://2024.esec-fse.org/details/fse-2024-research-papers/13/LILAC-Log-Parsing-using-LLMs-with-Adaptive-Parsing-Cache) (Jiang et al., FSE 2024) pairs an LLM extractor with an adaptive parsing cache.

For storage listings, pathshape models nested folder trees that repeat under different sibling names. It weighs both file counts and known bytes, then reports exact counts for the selected rows and the remainder.

### Syntactic string profilers and grammar learners (FlashProfile, LearnPADS, AutoPattern, `grex`)

[FlashProfile](https://www.cs.ucla.edu/~todd/research/oopsla18.pdf) (Padhi et al., OOPSLA 2018) clusters strings using complete-linkage clustering over syntactic dissimilarity and synthesizes compact regex-like profiles. [LearnPADS](https://pads.cs.tufts.edu/papers/sigmod08.pdf) (Fisher et al., SIGMOD 2008; inference algorithm in [POPL 2008](https://www.cs.princeton.edu/~dpw/papers/learningpopl08-final.pdf)) infers structured ad-hoc data descriptions guided by a minimum description length (MDL) objective. [AutoPattern](https://arxiv.org/abs/2408.03005) (arXiv 2024; [DASFAA 2026](https://dasfaa2026.github.io/program/research-papers.html)) discovers compact string patterns to validate semi-structured string data. [`grex`](https://github.com/pemistahl/grex) generates regular expressions from concrete example strings.

pathshape borrows the idea of compact structural profiling but specializes it for slash-delimited hierarchies, byte-aware ranking, companion sidecar grouping (such as `.cram` beside `.cram.crai`), and two-pass accounting. Discovery and per-row evidence are bounded. Scope totals need one record per immediate folder.

### URL path clusterers and sequence tools (DustBuster, `clusterpath`, `fileseq`, `pyseq`, `clique`)

[DustBuster](https://archives.iw3c2.org/www2007/papers/paper194.pdf) (Bar-Yossef, Keidar, and Schonfeld, WWW 2007) finds different URLs with similar text (DUST) by mining candidate URL rewrite rules from logs without fetching pages, then validating those rules on sampled pages.

[`optimiweb/clusterpath`](https://optimi.com/en/docs/clusterpath) ([Go API](https://pkg.go.dev/github.com/optimiweb/clusterpath)) normalizes URL paths with bounded online learning and supports freezing learned state (`Freeze` / `Apply`) for two-pass replay. pathshape does not implement URL-specific normalization such as query-string canonicalization. It focuses on slash-delimited inventory accounting, byte rollups, and repeated-folder trees.

VFX sequence libraries—[`fileseq`](https://github.com/justinfx/fileseq) ([`gofileseq`](https://github.com/justinfx/gofileseq)), [`pyseq`](https://github.com/rsgalloway/pyseq) (which also walks directories and reports sequence disk usage), and [`clique`](https://clique.readthedocs.io/en/stable/tutorial.html) (which groups arbitrary strings with changing numerical components and exposes a remainder)—excel at numbered sequences. pathshape extends beyond numeric frames to multi-level repeated directory trees, observed cross-capture equality, non-numeric ID families, and byte-weighted selection under a display budget.

### Relational summarization and cloud catalogs (Smart Drill-Down, Goods, Purview, Glue, LinkAhead)

[Smart Drill-Down](https://www.vldb.org/pvldb/vol8/p1928-joglekar.pdf) (Joglekar et al., VLDB 2015; full algorithm in [arXiv:1412.0364](https://arxiv.org/abs/1412.0364)) uses a greedy approximation to maximize weighted marginal tuple coverage under a row budget, and [Discovering Top-*k* Relevant and Diversified Rules](https://doi.org/10.1145/3677131) (PACMMOD 2024; [SIGMOD 2025](https://2025.sigmod.org/program_full_detail.shtml)) formulates top-*k* relevant and diverse rule selection directly. Both operate on fixed relational schemas rather than variable-depth path trees weighted by file sizes.

[Google Goods](https://research.google.com/pubs/archive/45390.pdf) (Halevy et al., SIGMOD 2016) abstracts physical dataset paths along dimensions such as timestamps and versions into a granularity semilattice and assigns each dataset to a cluster. [Microsoft Purview](https://learn.microsoft.com/en-us/purview/data-map-resource-sets) groups multi-component paths using built-in patterns. Enabling Advanced Resource Sets adds custom pattern rules, partition counts, and aggregate file sizes.

[AWS Glue crawlers](https://docs.aws.amazon.com/glue/latest/dg/aws-glue-programming-etl-partitions.html) detect Hive-style partition hierarchies, and [LinkAhead](https://www.mdpi.com/2306-5729/9/2/24) (Data 2024, §3.3) uses manually authored hierarchical mappings and regular expressions to extract semantic data models from file trees (discussing ML-assisted authoring as prospective work). pathshape runs locally as a Go library or CLI and requires only path names and optional file sizes, with no catalog service required.

### Disk-usage, weighted-tree, and indexing tools (`du`, `ncdu`, `dust`, `treesum`, `Icicle`)

[GNU `du`](https://www.gnu.org/software/coreutils/manual/html_node/du-invocation.html) and [`ncdu`](https://dev.yorhel.nl/ncdu/man/2_0) aggregate disk usage by directory (with explicit handling for hard-linked files and apparent vs. allocated sizes), [`dust`](https://github.com/bootandy/dust) adds visual tree bars and file-type grouping, [`metov/treesum`](https://pypi.org/project/treesum/) expands the heaviest branches of a weighted tree under a display budget, and [Icicle](https://arxiv.org/abs/2604.10295) (2026) provides scalable HPC filesystem metadata indexing and aggregation by user, group, and directory. None of these collapses sibling filenames or repeated subtrees into parameterized naming patterns.

## Algorithmic foundations

Three ideas help explain the design.

- **Bottom-*k* sampling:** Pass 1 draws on the bottom-*k* sketch framework of [Cohen and Kaplan](https://www.cs.tau.ac.il/~haimk/papers/p225-cohen.pdf) (whose coordinated rank assignments across sets provide the context for deterministic, mergeable sketches where `B_k(A ∪ B) = B_k(B_k(A) ∪ B_k(B))` for disjoint sets of unique keys), paired with a separate top-size list rather than weight-dependent priority sampling ([Duffield, Lund, and Thorup](https://arxiv.org/abs/cs/0509026)). See [Deterministic, mergeable sampling](architecture.md#deterministic-mergeable-sampling).
- **Compression-guided rule selection:** [Minimum description length (MDL)](https://www.cs.princeton.edu/~dpw/papers/learningpopl08-final.pdf) offers one way to formalize the trade-off between a compact model and its unexplained data. pathshape does not compute description lengths in bits or optimize a global MDL objective; it uses explicit heuristics for that trade-off—a row budget, repeat counts beyond one representative instance, folder-versus-leaf competition, and coverage-based abstention.
- **Anti-chaining core intersection:** Repeated-folder clustering shares the anti-chaining motivation of [complete-linkage clustering](https://nlp.stanford.edu/IR-book/completelink.html) (also used in FlashProfile), without computing complete-link pairwise distances. Instead, each cluster maintains a shared intersection of relative shapes that must cover at least half of every member's sampled files, preventing a chain from joining folders with no common shape. See [Finding repeated folders with missing or optional files](architecture.md#finding-repeated-folders-with-missing-or-optional-files).

## Sibling evidence and literal vocabularies

pathshape relies on **sibling evidence** ([architecture.md](architecture.md#layer-2-sibling-corroboration-and-discovery)) to decide when short codes, numeric prefixes, and opaque identifiers should vary. Sidecar grouping uses structural relationships between filename patterns rather than domain-specific extension lists.

The engine still retains three small literal vocabularies in [tokens.go](../tokens.go):

- **Descriptor names** (`README`, `LICENSE`, `COPYING`, `manifest`, `dataset_config`, `dataset_description`), which pathshape tracks separately even when a pattern row owns them.
- **Parquet codec suffixes** (`.snappy.parquet`, `.zstd.parquet`, `.gz.parquet`, `.lz4.parquet`).
- **Compression suffixes** (`.gz`, `.zst`, `.bz2`, `.xz`, `.snappy`).

These narrow lists handle common archive conventions without embedding domain-specific dictionaries for genomics, cloud logs, or scientific projects.

## Exact accounting vs. discovery quality

In exact mode (the default), pathshape separates heuristic discovery from deterministic recount. That separation guarantees accurate counts for the rules selected, not that those rules match a human's intended organization of the dataset:

- A learned rule can be too broad, too narrow, or absent if its layout was rare in the sample.
- Exact recount establishes how many entries and known bytes the selected rules own, and accounts for everything else in `Outside`.
- If the selected rows fall below the coverage thresholds, the summary abstains. The default table then shows the largest patterns found and, when that information is available, the folders to explore.
