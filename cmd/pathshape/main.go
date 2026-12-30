// Copyright 2026 Varve Systems Ltd
// SPDX-License-Identifier: Apache-2.0

// Command pathshape summarizes large path listings or local directories into a
// small set of repeating layout patterns with exact file counts and byte totals.
package main

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"math/bits"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/varveio/pathshape"
	"github.com/varveio/pathshape/internal/termtext"
)

var (
	version   = ""
	commit    = ""
	buildDate = ""
)

const homeURL = "https://varve.io/pathshape"

const (
	exitOK    = 0
	exitError = 1
	exitUsage = 2
)

type cliConfig struct {
	input         string
	nullDelim     bool
	prefix        string
	asJSON        bool
	emitRules     string
	rulesFile     string
	estimate      bool
	workers       int
	all           bool
	showOutside   int
	fields        bool
	folders       bool
	patterns      bool
	width         int
	noColor       bool
	bufferSize    int64
	selectGroup   int
	selectOutside bool
	explain       bool
	showVer       bool
	target        string
}

type usageError struct{ err error }

func (e usageError) Error() string { return e.err.Error() }
func (e usageError) Unwrap() error { return e.err }

func resolvedVersion() (ver, rev, built string) {
	ver, rev, built = version, commit, buildDate
	if info, ok := debug.ReadBuildInfo(); ok {
		if ver == "" && info.Main.Version != "" && info.Main.Version != "(devel)" {
			ver = strings.TrimPrefix(info.Main.Version, "v")
		}
		if rev == "" || built == "" {
			var dirty bool
			for _, s := range info.Settings {
				switch s.Key {
				case "vcs.revision":
					if rev == "" {
						rev = s.Value
					}
				case "vcs.time":
					if built == "" {
						built = s.Value
					}
				case "vcs.modified":
					dirty = s.Value == "true"
				}
			}
			if commit == "" && rev != "" {
				if len(rev) > 12 {
					rev = rev[:12]
				}
				if dirty {
					rev += "-dirty"
				}
			}
		}
	}
	if ver == "" {
		ver = "0.3.0-dev"
	}
	if rev == "" {
		rev = "unknown"
	}
	if built == "" {
		built = "unknown"
	}
	return ver, rev, built
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), interruptSignals...)
	defer stop()

	code := run(ctx, os.Args[1:], os.Stdin, os.Stdout, os.Stderr)
	os.Exit(code)
}

func checkEmitRulesTarget(emitRules, target string) error {
	if emitRules == "" || emitRules == "-" || isStdinTarget(target) {
		return nil
	}
	if filepath.Clean(emitRules) == filepath.Clean(target) {
		return fmt.Errorf("--emit-rules %q would overwrite input %q", emitRules, target)
	}
	outInfo, outErr := os.Stat(emitRules)
	inInfo, inErr := os.Stat(target)
	if outErr == nil && inErr == nil && os.SameFile(outInfo, inInfo) {
		return fmt.Errorf("--emit-rules %q would overwrite input %q", emitRules, target)
	}
	return nil
}

// shellQuoteArg quotes s as one shell argument that is also safe to print: a
// name with control or format characters, or bytes that are not UTF-8, is
// written as $'...', which bash, zsh and ksh read back exactly.
func shellQuoteArg(s string) string {
	if s == "" {
		return "''"
	}
	if !termtext.Clean(s) {
		var b strings.Builder
		b.WriteString("$'")
		for i := 0; i < len(s); {
			r, size := utf8.DecodeRuneInString(s[i:])
			switch {
			case r == '\'' || r == '\\':
				b.WriteByte('\\')
				b.WriteRune(r)
			case r == utf8.RuneError && size == 1 || termtext.Unsafe(r):
				for _, c := range []byte(s[i : i+size]) {
					fmt.Fprintf(&b, `\%03o`, c)
				}
			default:
				b.WriteRune(r)
			}
			i += size
		}
		b.WriteString("'")
		return b.String()
	}
	safe := true
	for _, r := range s {
		if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') ||
			r == '/' || r == '.' || r == '_' || r == '-' || r == ':' || r == '=' || r == '+') {
			safe = false
			break
		}
	}
	if safe {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// formatCLIError is err's message made safe for a terminal, since it may hold
// a file name.
func formatCLIError(err error) string {
	return termtext.Escape(strings.TrimPrefix(err.Error(), "pathshape: "))
}

func run(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	cfg, err := parseFlags(args)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			writeUsage(stdout)
			return exitOK
		}
		fmt.Fprintf(stderr, "pathshape: %s\nTry 'pathshape --help' for more information.\n", formatCLIError(err))
		return exitUsage
	}
	if cfg.showVer {
		ver, rev, built := resolvedVersion()
		fmt.Fprintf(stdout, "pathshape %s (commit %s, built %s, algorithm %s, rules format %d)\n%s\n",
			ver, rev, built, pathshape.AlgorithmVersion, pathshape.RulesFormat, homeURL)
		return exitOK
	}

	if err := execute(ctx, cfg, stdin, stdout, stderr); err != nil {
		var ue usageError
		if errors.As(err, &ue) {
			fmt.Fprintf(stderr, "pathshape: %s\n", formatCLIError(ue.err))
			return exitUsage
		}
		fmt.Fprintf(stderr, "pathshape: %s\n", formatCLIError(err))
		return exitError
	}
	return exitOK
}

func writeUsage(w io.Writer) {
	fmt.Fprintf(w, `Usage: pathshape [flags] [PATH]

Summarize a local directory or path listing into repeating layout patterns,
with exact file counts and byte totals. Discovery is sampled; recount is exact.

With no PATH (or PATH "-"), reads a listing from standard input.
When PATH is a directory, walks its regular files without following symlinks.

Input:
  --input FORMAT      listing format: auto, paths, size-key, key-size, or s3-ls (default auto)
  -0, --null          read NUL-delimited records (for find -print0, or with
                      --input size-key for find -printf '%%s\t%%P\0')
  --prefix PREFIX     limit summary to paths under this prefix (normalized with trailing /)
  --buffer BYTES      in-memory stdin buffer in bytes before spilling to a temp file (default 16777216)

Modes:
  --estimate          single-pass sampled estimate without Pass 2 recount
  --emit-rules FILE   write learned Rules JSON (format 4) to file (or - for stdout)
  --rules FILE        load saved Rules JSON and run a single-pass exact recount
  --select N          print paths owned by 1-based pattern group N (exact ownership)
  --outside           print paths falling outside all selected patterns
  --workers N         concurrent recount lanes (>= 1, capped at 2*GOMAXPROCS) (default 1)

Output:
  --json              write the summary as JSON
  --explain           explain caps, abstention, rules, and field decisions
  --all               show all retained patterns and folders without folding smaller rows
  --show-outside N    show up to N representative outside-pattern filenames in the table
  --fields            show per-field ranges, continuity, and observed values
  --folders           show immediate folders instead of patterns
  --patterns          show patterns even when the summary abstains
  --width N           table width in terminal columns (0 for unlimited) (default 0)
  --no-color          disable ANSI color in terminal output

Info:
  -h, --help          print this help message
  --version           print version and algorithm details

Examples:
  pathshape ./dataset
  aws s3 ls --recursive s3://my-bucket | pathshape
  find . -type f -print0 | pathshape -0
  pathshape --json --emit-rules rules.json listing.tsv
  pathshape --rules rules.json --workers 4 listing.tsv
  pathshape --rules rules.json --outside listing.tsv

Docs: %s
`, homeURL)
}

// reorderFlags moves flag arguments ahead of positional arguments so users can
// pass flags after PATH (e.g. "pathshape ./dataset --json"), while preserving
// "--" as the end-of-flags terminator and "-" as the stdin positional target.
func reorderFlags(args []string, fs *flag.FlagSet) []string {
	flags := make([]string, 0, len(args))
	pos := make([]string, 0, 2)
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			pos = append(pos, args[i:]...)
			break
		}
		if len(arg) > 1 && arg[0] == '-' {
			flags = append(flags, arg)
			if strings.Contains(arg, "=") {
				continue
			}
			name := strings.TrimPrefix(strings.TrimPrefix(arg, "-"), "-")
			if f := fs.Lookup(name); f != nil {
				bf, isBool := f.Value.(interface{ IsBoolFlag() bool })
				if (!isBool || !bf.IsBoolFlag()) && i+1 < len(args) {
					i++
					flags = append(flags, args[i])
				}
			}
			continue
		}
		pos = append(pos, arg)
	}
	return append(flags, pos...)
}

func parseFlags(args []string) (cliConfig, error) {
	var cfg cliConfig
	fs := flag.NewFlagSet("pathshape", flag.ContinueOnError)
	fs.SetOutput(io.Discard)

	fs.StringVar(&cfg.input, "input", "auto", "listing format: auto, paths, size-key, key-size, or s3-ls")
	fs.BoolVar(&cfg.nullDelim, "null", false, "read NUL-delimited records (for find -print0)")
	fs.BoolVar(&cfg.nullDelim, "0", false, "shorthand for --null")
	fs.StringVar(&cfg.prefix, "prefix", "", "limit summary to paths under this prefix (normalized with trailing /)")
	fs.BoolVar(&cfg.asJSON, "json", false, "write the summary as JSON")
	fs.BoolVar(&cfg.explain, "explain", false, "explain caps, abstention, rules, and field decisions")
	fs.StringVar(&cfg.emitRules, "emit-rules", "", "write learned Rules JSON (format 4) to file (or - for stdout)")
	fs.StringVar(&cfg.rulesFile, "rules", "", "load saved Rules JSON and run a single-pass exact recount")
	fs.BoolVar(&cfg.estimate, "estimate", false, "single-pass sampled estimate without Pass 2 recount")
	fs.IntVar(&cfg.selectGroup, "select", 0, "print paths owned by 1-based pattern group N")
	fs.BoolVar(&cfg.selectOutside, "outside", false, "print paths falling outside all selected patterns")
	fs.IntVar(&cfg.workers, "workers", 1, "concurrent recount lanes (>= 1, capped at 2*GOMAXPROCS)")
	fs.BoolVar(&cfg.all, "all", false, "show all patterns and folders without folding smaller rows")
	fs.IntVar(&cfg.showOutside, "show-outside", 0, "show up to N representative outside-pattern filenames in the table")
	fs.BoolVar(&cfg.fields, "fields", false, "show per-field ranges, continuity, and top values")
	fs.BoolVar(&cfg.folders, "folders", false, "show immediate folders instead of patterns")
	fs.BoolVar(&cfg.patterns, "patterns", false, "show patterns even when the summary abstains")
	fs.IntVar(&cfg.width, "width", 0, "table width in terminal columns (0 for unlimited)")
	fs.BoolVar(&cfg.noColor, "no-color", false, "disable ANSI color in terminal output")
	fs.Int64Var(&cfg.bufferSize, "buffer", 16<<20, "in-memory stdin buffer in bytes before spilling to a temp file")
	fs.BoolVar(&cfg.showVer, "version", false, "print version and algorithm details")

	if err := fs.Parse(reorderFlags(args, fs)); err != nil {
		return cfg, err
	}
	selectSet := false
	showOutsideSet := false
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "select":
			selectSet = true
		case "show-outside":
			showOutsideSet = true
		}
	})
	if fs.NArg() > 1 {
		return cfg, fmt.Errorf("expected at most one PATH argument, got %d", fs.NArg())
	}
	if fs.NArg() == 1 {
		cfg.target = fs.Arg(0)
	}
	if cfg.prefix != "" {
		cfg.prefix = strings.TrimPrefix(cfg.prefix, "./")
		if cfg.prefix != "" && !strings.HasSuffix(cfg.prefix, "/") {
			cfg.prefix += "/"
		}
	}
	if cfg.nullDelim && cfg.input == "s3-ls" {
		return cfg, errors.New("--null cannot be used with --input=s3-ls, which is newline-delimited")
	}
	switch cfg.input {
	case "auto", "paths", "size-key", "key-size", "s3-ls":
	default:
		return cfg, fmt.Errorf("unsupported --input %q (want auto, paths, size-key, key-size, or s3-ls)", cfg.input)
	}
	if selectSet && cfg.selectGroup < 1 {
		return cfg, errors.New("--select must be >= 1")
	}
	if cfg.selectGroup > 0 && cfg.selectOutside {
		return cfg, errors.New("cannot specify both --select and --outside")
	}
	selecting := cfg.selectGroup > 0 || cfg.selectOutside
	if selecting {
		if cfg.estimate {
			return cfg, errors.New("--select/--outside requires exact ownership and cannot be combined with --estimate")
		}
		if cfg.asJSON || cfg.explain || cfg.all || showOutsideSet || cfg.fields || cfg.folders || cfg.patterns || cfg.emitRules == "-" {
			return cfg, errors.New("--select/--outside writes matching paths to stdout and cannot be combined with summary or stdout rules flags")
		}
	}
	if cfg.explain && cfg.asJSON {
		return cfg, errors.New("cannot specify both --explain and --json")
	}
	if cfg.folders && cfg.patterns {
		return cfg, errors.New("cannot specify both --folders and --patterns")
	}
	if cfg.estimate && cfg.rulesFile != "" {
		return cfg, errors.New("cannot specify both --estimate and --rules")
	}
	if cfg.emitRules == "-" {
		if cfg.asJSON || cfg.explain || cfg.all || showOutsideSet || cfg.fields || cfg.folders || cfg.patterns {
			return cfg, errors.New("--emit-rules - writes rules JSON to stdout and cannot be combined with summary output flags")
		}
	}
	if cfg.workers < 1 {
		return cfg, errors.New("--workers must be >= 1")
	}
	if cfg.width < 0 {
		return cfg, errors.New("--width must be >= 0")
	}
	if cfg.showOutside < 0 {
		return cfg, errors.New("--show-outside must be >= 0")
	}
	if cfg.bufferSize < 0 {
		return cfg, errors.New("--buffer must be >= 0")
	}
	return cfg, nil
}

func execute(ctx context.Context, cfg cliConfig, stdin io.Reader, stdout, stderr io.Writer) error {
	var loadedRules *pathshape.Rules
	if cfg.rulesFile != "" {
		raw, err := os.ReadFile(cfg.rulesFile)
		if err != nil {
			return fmt.Errorf("read rules: %w", err)
		}
		var r pathshape.Rules
		if err := json.Unmarshal(raw, &r); err != nil {
			return fmt.Errorf("parse rules: %w", err)
		}
		if cfg.prefix != "" && cfg.prefix != r.Prefix() {
			return usageError{fmt.Errorf("--prefix %q does not match loaded rules prefix %q", cfg.prefix, r.Prefix())}
		}
		cfg.prefix = r.Prefix()
		loadedRules = &r
	}

	if err := checkEmitRulesTarget(cfg.emitRules, cfg.target); err != nil {
		return usageError{err}
	}

	selecting := cfg.selectGroup > 0 || cfg.selectOutside
	rulesOnlyStdout := cfg.emitRules == "-" && loadedRules == nil
	singlePass := (loadedRules != nil || cfg.estimate || rulesOnlyStdout) && !selecting
	var notes scanNotes
	src, label, isDir, cleanup, err := openSource(ctx, cfg, stdin, stderr, singlePass, &notes)
	if err != nil {
		return err
	}
	defer cleanup()

	var (
		rules   *pathshape.Rules
		summary pathshape.Summary
		baseFP  passFingerprint
		hasFP   bool
	)

	switch {
	case loadedRules != nil:
		rules = loadedRules
		recountSrc := src
		if selecting {
			hasFP = true
			recountSrc = func(yield func(string, int64) error) error {
				return src(func(key string, size int64) error {
					baseFP.add(key, size)
					return yield(key, size)
				})
			}
		}
		summary, err = recountStream(ctx, rules, recountSrc, cfg.workers)
		if err != nil {
			return err
		}
	case rulesOnlyStdout:
		sampler := pathshape.NewSampler(pathshape.InferenceSampleK)
		if err := src(func(key string, size int64) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			return sampler.Add(key, size)
		}); err != nil {
			return err
		}
		rules, err = pathshape.Learn(ctx, sampler, cfg.prefix)
		if err != nil {
			return err
		}
		return writeRules(stdout, rules)
	case cfg.estimate:
		sampler := pathshape.NewSampler(pathshape.InferenceSampleK)
		if err := src(func(key string, size int64) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			return sampler.Add(key, size)
		}); err != nil {
			return err
		}
		rules, err = pathshape.Learn(ctx, sampler, cfg.prefix)
		if err != nil {
			return err
		}
		summary, err = rules.Summarize(ctx, sampler)
		if err != nil {
			return err
		}
	default:
		// Two-pass exact pipeline: sample + learn, then recount (optionally parallel),
		// verifying that both passes observed the same set of (key, size) entries.
		sampler := pathshape.NewSampler(pathshape.InferenceSampleK)
		hasFP = true
		if err := src(func(key string, size int64) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			baseFP.add(key, size)
			return sampler.Add(key, size)
		}); err != nil {
			return err
		}
		rules, err = pathshape.Learn(ctx, sampler, cfg.prefix)
		if err != nil {
			return err
		}
		var pass2 passFingerprint
		checkedSrc := func(yield func(string, int64) error) error {
			return src(func(key string, size int64) error {
				pass2.add(key, size)
				return yield(key, size)
			})
		}
		summary, err = recountStream(ctx, rules, checkedSrc, cfg.workers)
		if err != nil {
			return err
		}
		if baseFP != pass2 {
			return errors.New("input changed between discovery and recount passes")
		}
	}

	if cfg.emitRules != "" {
		if cfg.emitRules == "-" {
			return writeRules(stdout, rules)
		}
		var buf bytes.Buffer
		if err := writeRules(&buf, rules); err != nil {
			return err
		}
		if err := os.WriteFile(cfg.emitRules, buf.Bytes(), 0o644); err != nil {
			return fmt.Errorf("write rules: %w", err)
		}
	}

	if selecting {
		matcher := summary.Matcher()
		if cfg.selectGroup > 0 && cfg.selectGroup > matcher.Groups() {
			return usageError{fmt.Errorf("--select %d out of range (summary has %d pattern groups)", cfg.selectGroup, matcher.Groups())}
		}
		delim := byte('\n')
		if cfg.nullDelim {
			delim = 0
		}
		// Names are written as they are, for another program to read, except
		// to a terminal, which would act on their control characters.
		escape := isCharDevice(stdout)
		var withNewline int64
		bw := bufio.NewWriterSize(stdout, 64*1024)
		var selectFP passFingerprint
		err := src(func(key string, size int64) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			selectFP.add(key, size)
			rel := strings.TrimPrefix(key, cfg.prefix)
			group := matcher.MatchGroup(rel, size)
			want := (cfg.selectOutside && group == 0) || (cfg.selectGroup > 0 && group == cfg.selectGroup)
			if !want {
				return nil
			}
			if delim == '\n' && strings.Contains(key, "\n") {
				withNewline++
			}
			if escape {
				key = termtext.Escape(key)
			}
			if _, err := bw.WriteString(key); err != nil {
				return err
			}
			return bw.WriteByte(delim)
		})
		if err != nil {
			return err
		}
		if err := bw.Flush(); err != nil {
			return err
		}
		if hasFP && selectFP != baseFP {
			return errors.New("input changed while selecting paths")
		}
		if withNewline > 0 && !escape && stderr != nil {
			fmt.Fprintf(stderr, "note: %d selected path(s) contain newlines and span several lines; use -0 for NUL-delimited output\n", withNewline)
		}
		emitScanNotes(stderr, cfg, summary, loadedRules != nil, &notes)
		return nil
	}

	if cfg.asJSON {
		summary.Prefix = cfg.prefix
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(summary); err != nil {
			return err
		}
		emitScanNotes(stderr, cfg, summary, loadedRules != nil, &notes)
		return nil
	}

	opts := pathshape.TableOptions{
		Width:       cfg.width,
		Color:       stdoutColor(stdout, cfg.noColor),
		Full:        cfg.all,
		ShowOutside: cfg.showOutside,
		Values:      cfg.fields,
		Names:       pathshape.OptionNames{Values: "--fields", Full: "--all"},
		Replayed:    loadedRules != nil,
	}
	if cfg.folders {
		opts.View = pathshape.ViewFolders
	} else if cfg.patterns {
		opts.View = pathshape.ViewLayouts
	}
	if !isStdinTarget(cfg.target) {
		target := cfg.target
		basePrefix := cfg.prefix
		opts.FolderCommand = func(folder string) string {
			if isDir {
				nextDir := filepath.Join(target, filepath.FromSlash(basePrefix), folder)
				return fmt.Sprintf("pathshape %s", shellQuoteArg(nextDir))
			}
			nextPrefix := basePrefix + folder + "/"
			return fmt.Sprintf("pathshape --prefix %s %s", shellQuoteArg(nextPrefix), shellQuoteArg(target))
		}
	}
	headerLabel := label
	if cfg.prefix != "" {
		headerLabel = label + ":" + cfg.prefix
	}
	if cfg.explain {
		if err := pathshape.WriteExplain(stdout, summary, headerLabel); err != nil {
			return err
		}
		emitScanNotes(stderr, cfg, summary, loadedRules != nil, &notes)
		return nil
	}
	if err := pathshape.WriteTable(stdout, summary, headerLabel, "", opts); err != nil {
		return err
	}
	if summary.Inference.Estimate != nil && opts.ShowOutside > 0 && stderr != nil {
		fmt.Fprintln(stderr, "note: --show-outside has no effect on an incomplete-sample estimate (outside examples require exact recount)")
	}
	if summary.Total.Unsized > 0 && !summary.Total.Sizeless() && stderr != nil {
		unit := "files"
		if summary.Total.Unsized == 1 {
			unit = "file"
		}
		fmt.Fprintf(stderr, "note: %d %s had unknown size and are excluded from byte totals\n", summary.Total.Unsized, unit)
	}
	emitScanNotes(stderr, cfg, summary, loadedRules != nil, &notes)
	return nil
}

type scanNotes struct {
	seenEntries int64
	nullNewline bool
	// comments is the leading "#" lines that format detection skipped.
	comments int
	// dotSlash reports keys kept as written that begin with "./", which no
	// --prefix matches.
	dotSlash bool
}

func emitScanNotes(stderr io.Writer, cfg cliConfig, summary pathshape.Summary, usedSavedRules bool, notes *scanNotes) {
	if stderr == nil {
		return
	}
	if notes != nil && notes.nullNewline {
		fmt.Fprintln(stderr, "note: --null read 1 entry containing newlines; omit -0 for newline-delimited listings")
	}
	if notes != nil && notes.comments > 0 {
		fmt.Fprintf(stderr, "note: skipped %d leading comment line(s) starting with #; pass --input to choose the format yourself\n", notes.comments)
	}
	if cfg.prefix != "" && summary.Total.Count == 0 && notes != nil && notes.seenEntries > 0 {
		hint := ""
		if notes.dotSlash {
			if cfg.nullDelim {
				hint = ` (keys here start with "./"; list them without it, such as find -printf '%s\t%P\0')`
			} else {
				hint = ` (keys here start with "./"; list them without it, such as find -printf '%s\t%P\n')`
			}
		}
		fmt.Fprintf(stderr, "note: --prefix %q matched no entries%s\n", cfg.prefix, hint)
	}
	if slices.Contains(summary.Inference.Reasons, pathshape.ReasonFolderRulesDropped) {
		advice := ""
		if usedSavedRules {
			advice = "; re-learn the rules on the current listing to get them back"
		}
		fmt.Fprintf(stderr, "note: a file matched both a repeated-folder pattern and a file-name pattern, so this summary leaves repeated folders out%s\n", advice)
	}
	if usedSavedRules && summary.Total.Count > 0 && summary.Outside.Measure.Count*2 > summary.Total.Count {
		pct := (summary.Outside.Measure.Count*100 + summary.Total.Count/2) / summary.Total.Count
		fmt.Fprintf(stderr, "note: saved rules left %d%% of files outside patterns; consider re-learning rules on the current listing\n", pct)
	}
}

// stdoutColor reports whether terminal ANSI color should be enabled for w.
// Non-terminals, --no-color, non-empty NO_COLOR, and TERM=dumb disable color.
func stdoutColor(w io.Writer, noColor bool) bool {
	if noColor || os.Getenv("NO_COLOR") != "" || os.Getenv("TERM") == "dumb" {
		return false
	}
	return isCharDevice(w)
}

type passFingerprint struct {
	entries int64
	lo, hi  uint64
}

func fnv1a128Step(hi, lo uint64, c byte) (uint64, uint64) {
	lo ^= uint64(c)
	s0, s1 := bits.Mul64(0x13b, lo)
	s0 += lo<<24 + 0x13b*hi
	return s0, s1
}

// add folds (key, size) into an order-independent 128-bit sum of FNV-1a
// hashes with zero heap allocations.
func (f *passFingerprint) add(key string, size int64) {
	const (
		offset128Higher = 0x6c62272e07bb0142
		offset128Lower  = 0x62b821756295c58d
	)
	hi, lo := uint64(offset128Higher), uint64(offset128Lower)
	u := uint64(size)
	for range 8 {
		hi, lo = fnv1a128Step(hi, lo, byte(u))
		u >>= 8
	}
	hi, lo = fnv1a128Step(hi, lo, 0)
	for i := range len(key) {
		hi, lo = fnv1a128Step(hi, lo, key[i])
	}
	f.entries++
	// Sum rather than XOR, so that a repeated entry does not cancel itself out.
	var carry uint64
	f.lo, carry = bits.Add64(f.lo, lo, 0)
	f.hi, _ = bits.Add64(f.hi, hi, carry)
}

func writeRules(w io.Writer, rules *pathshape.Rules) error {
	raw, err := json.MarshalIndent(rules, "", "  ")
	if err != nil {
		return fmt.Errorf("encode rules: %w", err)
	}
	raw = append(raw, '\n')
	_, err = w.Write(raw)
	return err
}

func recountStream(ctx context.Context, rules *pathshape.Rules, scan pathshape.Scan, workers int) (pathshape.Summary, error) {
	if workers <= 1 {
		return rules.Recount(ctx, scan, pathshape.UnknownCount)
	}
	workers = min(workers, runtime.GOMAXPROCS(0)*2)
	count := rules.Count(pathshape.UnknownCount)
	prefix := rules.Prefix()

	type entry struct {
		key  string
		size int64
	}
	const batchSize = 512
	ch := make(chan []entry, workers*2)
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	var (
		wg         sync.WaitGroup
		mu         sync.Mutex
		firstErr   error
		totalTally pathshape.ScopeTally
	)
	recordErr := func(err error) {
		if err == nil {
			return
		}
		mu.Lock()
		if firstErr == nil {
			firstErr = err
		}
		mu.Unlock()
		cancel()
	}

	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			lane := count.Lane()
			var tally pathshape.ScopeTally
			for batch := range ch {
				for _, e := range batch {
					if err := lane.Add(e.key, e.size); err != nil {
						recordErr(err)
						return
					}
					relKey := strings.TrimPrefix(e.key, prefix)
					if err := tally.Add(relKey, e.size); err != nil {
						recordErr(err)
						return
					}
				}
			}
			if err := count.Fold(lane); err != nil {
				recordErr(err)
				return
			}
			mu.Lock()
			err := totalTally.Merge(&tally)
			mu.Unlock()
			recordErr(err)
		}()
	}

	batch := make([]entry, 0, batchSize)
	sendBatch := func(b []entry) error {
		select {
		case ch <- b:
			return nil
		case <-runCtx.Done():
			return runCtx.Err()
		}
	}
	scanErr := scan(func(key string, size int64) error {
		if err := runCtx.Err(); err != nil {
			return err
		}
		batch = append(batch, entry{key: key, size: size})
		if len(batch) == batchSize {
			if err := sendBatch(batch); err != nil {
				return err
			}
			batch = make([]entry, 0, batchSize)
		}
		return nil
	})
	if scanErr == nil && len(batch) > 0 {
		scanErr = sendBatch(batch)
	}
	close(ch)
	wg.Wait()

	if firstErr != nil {
		return pathshape.Summary{}, firstErr
	}
	if scanErr != nil {
		return pathshape.Summary{}, scanErr
	}
	return count.Summary(ctx, totalTally.Figures())
}

func isProcessSubstitutionPipe(target string) bool {
	if !strings.HasPrefix(target, "/dev/fd/") && !strings.HasPrefix(target, "/proc/self/fd/") {
		return false
	}
	st, err := os.Stat(target)
	if err != nil {
		return false
	}
	return st.Mode()&os.ModeNamedPipe != 0
}

func isStdinTarget(target string) bool {
	return target == "" || target == "-" || (runtime.GOOS != "windows" && target == "/dev/stdin")
}

func openSource(ctx context.Context, cfg cliConfig, stdin io.Reader, stderr io.Writer, singlePass bool, notes *scanNotes) (pathshape.Scan, string, bool, func(), error) {
	noop := func() {}
	if !isStdinTarget(cfg.target) {
		lstatTarget := cfg.target
		if trimmed := strings.TrimRight(lstatTarget, "/\\"); trimmed != "" {
			lstatTarget = trimmed
		}
		info, err := os.Lstat(lstatTarget)
		if err != nil {
			return nil, "", false, noop, err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			if !isProcessSubstitutionPipe(lstatTarget) {
				return nil, "", false, noop, fmt.Errorf("refusing to follow symbolic link %q", cfg.target)
			}
			f, err := os.Open(cfg.target)
			if err != nil {
				return nil, "", false, noop, err
			}
			scan, _, spillCleanup, err := openStreamSource(ctx, cfg, f, singlePass, notes)
			if err != nil {
				_ = f.Close()
				return nil, "", false, noop, err
			}
			return scan, cfg.target, false, func() { spillCleanup(); _ = f.Close() }, nil
		}
		if info.IsDir() {
			scan, cleanup := openDirSource(ctx, lstatTarget, cfg.prefix, cfg.bufferSize, singlePass, stderr, notes)
			return scan, filepath.Clean(lstatTarget), true, cleanup, nil
		}
		f, err := os.Open(cfg.target)
		if err != nil {
			return nil, "", false, noop, err
		}
		if info.Mode().IsRegular() {
			pass := 0
			scan := func(yield func(string, int64) error) error {
				pass++
				if _, err := f.Seek(0, io.SeekStart); err != nil {
					return fmt.Errorf("rewind %s: %w", cfg.target, err)
				}
				var passNotes *scanNotes
				if pass == 1 {
					passNotes = notes
				}
				return parseListing(ctxReader{ctx: ctx, r: f}, cfg.input, cfg.nullDelim, cfg.prefix, passNotes, yield)
			}
			return scan, cfg.target, false, func() { _ = f.Close() }, nil
		}
		// Non-regular file (e.g. FIFO / process substitution): stream via spill buffer.
		scan, _, spillCleanup, err := openStreamSource(ctx, cfg, f, singlePass, notes)
		if err != nil {
			_ = f.Close()
			return nil, "", false, noop, err
		}
		return scan, cfg.target, false, func() { spillCleanup(); _ = f.Close() }, nil
	}

	if cfg.target == "" && isTerminal(stdin) {
		fmt.Fprintln(stderr, "pathshape: reading paths from stdin (Ctrl-D to finish, Ctrl-C to cancel, or pass a path; see --help)")
	}
	scan, label, cleanup, err := openStreamSource(ctx, cfg, stdin, singlePass, notes)
	return scan, label, false, cleanup, err
}

func isTerminal(r io.Reader) bool { return isCharDevice(r) }

// isCharDevice reports whether stream is an open character device, as a
// terminal is. Replaced in tests to exercise terminal escaping without a PTY.
var isCharDevice = defaultIsCharDevice

func defaultIsCharDevice(stream any) bool {
	f, ok := stream.(*os.File)
	if !ok {
		return false
	}
	info, err := f.Stat()
	if err != nil {
		return false
	}
	return info.Mode()&os.ModeCharDevice != 0
}

func openStreamSource(ctx context.Context, cfg cliConfig, stream io.Reader, singlePass bool, notes *scanNotes) (pathshape.Scan, string, func(), error) {
	noop := func() {}
	if singlePass {
		used := false
		scan := func(yield func(string, int64) error) error {
			if used {
				return errors.New("stdin cannot be replayed in single-pass mode")
			}
			used = true
			return parseListing(newCancelReader(ctx, stream), cfg.input, cfg.nullDelim, cfg.prefix, notes, yield)
		}
		return scan, "stdin", noop, nil
	}

	// Two-pass mode on a stream: read Pass 1 through io.TeeReader while
	// buffering up to cfg.bufferSize in memory (spilling to a temporary file
	// if larger), so Pass 2 is the only replay read.
	spill := &stdinSpill{limit: cfg.bufferSize}
	pass := 0
	scan := func(yield func(string, int64) error) error {
		pass++
		if pass == 1 {
			r := io.TeeReader(newCancelReader(ctx, stream), spill)
			if err := parseListing(r, cfg.input, cfg.nullDelim, cfg.prefix, notes, yield); err != nil {
				return err
			}
			return spill.finish()
		}
		r, err := spill.open()
		if err != nil {
			return err
		}
		defer r.Close()
		return parseListing(ctxReader{ctx: ctx, r: r}, cfg.input, cfg.nullDelim, cfg.prefix, nil, yield)
	}
	return scan, "stdin", spill.cleanup, nil
}

// openDirSource walks a local directory once. In single-pass mode it streams
// entries directly; in multi-pass mode it buffers Pass 1 entries into a spill
// snapshot so Pass 2 (and --select/--outside) replay the exact same snapshot
// without re-walking the filesystem or failing on live concurrent writes.
func openDirSource(ctx context.Context, root, prefix string, bufferSize int64, singlePass bool, stderr io.Writer, notes *scanNotes) (pathshape.Scan, func()) {
	walk := walkLocalDir(ctx, root, prefix, stderr, notes)
	if singlePass {
		return walk, func() {}
	}
	spill := &stdinSpill{limit: bufferSize}
	pass := 0
	scan := func(yield func(string, int64) error) error {
		pass++
		if pass == 1 {
			bw := bufio.NewWriterSize(spill, 64*1024)
			var hdr [12]byte
			err := walk(func(key string, size int64) error {
				binary.LittleEndian.PutUint64(hdr[:8], uint64(size))
				binary.LittleEndian.PutUint32(hdr[8:12], uint32(len(key)))
				if _, werr := bw.Write(hdr[:]); werr != nil {
					return werr
				}
				if _, werr := bw.WriteString(key); werr != nil {
					return werr
				}
				return yield(key, size)
			})
			if err != nil {
				return err
			}
			if err := bw.Flush(); err != nil {
				return err
			}
			return spill.finish()
		}
		rc, err := spill.open()
		if err != nil {
			return err
		}
		defer rc.Close()
		br := bufio.NewReaderSize(ctxReader{ctx: ctx, r: rc}, 64*1024)
		var hdr [12]byte
		var keyBuf []byte
		for {
			if _, err := io.ReadFull(br, hdr[:]); err != nil {
				if errors.Is(err, io.EOF) {
					return nil
				}
				return fmt.Errorf("replay directory snapshot: %w", err)
			}
			size := int64(binary.LittleEndian.Uint64(hdr[:8]))
			keyLen := int(binary.LittleEndian.Uint32(hdr[8:12]))
			if cap(keyBuf) < keyLen {
				keyBuf = make([]byte, keyLen)
			} else {
				keyBuf = keyBuf[:keyLen]
			}
			if _, err := io.ReadFull(br, keyBuf); err != nil {
				return fmt.Errorf("replay directory snapshot: %w", err)
			}
			if err := yield(string(keyBuf), size); err != nil {
				return err
			}
		}
	}
	return scan, spill.cleanup
}

type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}

type readChunk struct {
	data []byte
	err  error
}

// asyncReader wraps a potentially blocking stream (such as a terminal or pipe)
// so Read returns promptly when ctx is canceled instead of waiting for EOF.
type asyncReader struct {
	ctx     context.Context
	ch      chan readChunk
	pending []byte
	err     error
}

func newCancelReader(ctx context.Context, r io.Reader) io.Reader {
	if ctx.Done() == nil {
		return r
	}
	a := &asyncReader{
		ctx: ctx,
		ch:  make(chan readChunk, 1),
	}
	go func() {
		defer close(a.ch)
		buf := make([]byte, 32*1024)
		for {
			n, err := r.Read(buf)
			var data []byte
			if n > 0 {
				data = make([]byte, n)
				copy(data, buf[:n])
			}
			select {
			case a.ch <- readChunk{data: data, err: err}:
			case <-ctx.Done():
				return
			}
			if err != nil {
				return
			}
		}
	}()
	return a
}

func (a *asyncReader) Read(p []byte) (int, error) {
	if err := a.ctx.Err(); err != nil {
		return 0, err
	}
	if len(a.pending) > 0 {
		n := copy(p, a.pending)
		a.pending = a.pending[n:]
		return n, nil
	}
	if a.err != nil {
		return 0, a.err
	}
	select {
	case <-a.ctx.Done():
		return 0, a.ctx.Err()
	case chunk, ok := <-a.ch:
		if !ok {
			return 0, io.EOF
		}
		if len(chunk.data) > 0 {
			n := copy(p, chunk.data)
			a.pending = chunk.data[n:]
			a.err = chunk.err
			return n, nil
		}
		a.err = chunk.err
		if a.err == nil {
			return 0, nil
		}
		return 0, a.err
	}
}

type stdinSpill struct {
	limit    int64
	mem      bytes.Buffer
	tmp      *os.File
	tmpName  string
	recorded bool
}

func (s *stdinSpill) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if s.tmp == nil && int64(s.mem.Len()+len(p)) <= s.limit {
		return s.mem.Write(p)
	}
	if s.tmp == nil {
		f, err := os.CreateTemp("", "pathshape-stdin-*")
		if err != nil {
			return 0, fmt.Errorf("create temp spill file: %w", err)
		}
		s.tmp = f
		// Unlink immediately on Unix so even SIGKILL leaves no spill file behind.
		// On Windows removing an open file fails; retain tmpName for cleanup().
		if err := os.Remove(f.Name()); err != nil {
			s.tmpName = f.Name()
		}
		if s.mem.Len() > 0 {
			if _, err := s.tmp.Write(s.mem.Bytes()); err != nil {
				return 0, fmt.Errorf("spill stdin: %w", err)
			}
			s.mem.Reset()
		}
	}
	n, err := s.tmp.Write(p)
	if err != nil {
		return n, fmt.Errorf("spill stdin: %w", err)
	}
	return n, nil
}

func (s *stdinSpill) finish() error {
	s.recorded = true
	return nil
}

func (s *stdinSpill) open() (io.ReadCloser, error) {
	if !s.recorded {
		return nil, errors.New("stdin replay requested before Pass 1 completed")
	}
	if s.tmp != nil {
		if _, err := s.tmp.Seek(0, io.SeekStart); err != nil {
			return nil, fmt.Errorf("rewind spill file: %w", err)
		}
		return io.NopCloser(s.tmp), nil
	}
	return io.NopCloser(bytes.NewReader(s.mem.Bytes())), nil
}

func (s *stdinSpill) cleanup() {
	if s.tmp != nil {
		_ = s.tmp.Close()
		s.tmp = nil
	}
	if s.tmpName != "" {
		_ = os.Remove(s.tmpName)
		s.tmpName = ""
	}
}

const maxWalkWarnings = 5

const maxListingLineBytes = 4 * 1024 * 1024

// autoDetectLines is how many leading lines that look like plain paths
// --input=auto holds while it looks for a line that shows another format.
const autoDetectLines = 32

// heldLine is a leading line that --input=auto has not yet settled.
type heldLine struct {
	text string
	no   int
}

// settleLeading decides what the lines held before the first line of format
// mode, line no, were: a TSV header or "#" comments, which it skips, returning
// the number of comments. Anything else is an error, since reading either the
// held lines or the rest of the listing in the wrong format would miscount it.
func settleLeading(held []heldLine, mode string, no int) (comments int, err error) {
	rest := held
	for len(rest) > 0 && strings.HasPrefix(rest[0].text, "#") {
		rest = rest[1:]
	}
	comments = len(held) - len(rest)
	if len(rest) == 1 && mode != "s3-ls" && strings.Contains(rest[0].text, "\t") {
		rest = nil
	}
	if len(rest) == 0 {
		return comments, nil
	}
	return 0, fmt.Errorf("line %d looks like %s but line %d does not; remove the lines before the listing, or pass --input to choose a format", no, mode, rest[0].no)
}

func walkLocalDir(ctx context.Context, root, prefix string, stderr io.Writer, notes *scanNotes) pathshape.Scan {
	warned := make(map[string]struct{})
	pass := 0
	warnSkip := func(p string, err error) {
		if _, seen := warned[p]; seen {
			return
		}
		warned[p] = struct{}{}
		if len(warned) <= maxWalkWarnings {
			fmt.Fprintf(stderr, "pathshape: warning: skipping %s: %s\n", termtext.Escape(p), termtext.Escape(err.Error()))
		}
	}
	return func(yield func(string, int64) error) error {
		pass++
		err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if cerr := ctx.Err(); cerr != nil {
				return cerr
			}
			if err != nil {
				if p == root {
					return err
				}
				warnSkip(p, err)
				return nil
			}
			if d.IsDir() {
				if prefix != "" && p != root {
					if rel, relErr := filepath.Rel(root, p); relErr == nil {
						dirKey := filepath.ToSlash(rel) + "/"
						if !strings.HasPrefix(prefix, dirKey) && !strings.HasPrefix(dirKey, prefix) {
							if pass == 1 && notes != nil {
								notes.seenEntries++
							}
							return fs.SkipDir
						}
					}
				}
				return nil
			}
			if !d.Type().IsRegular() {
				return nil
			}
			rel, err := filepath.Rel(root, p)
			if err != nil {
				return err
			}
			key := filepath.ToSlash(rel)
			if pass == 1 && notes != nil {
				notes.seenEntries++
			}
			if prefix != "" && !strings.HasPrefix(key, prefix) {
				return nil
			}
			info, err := d.Info()
			if err != nil {
				warnSkip(p, err)
				return nil
			}
			return yield(key, info.Size())
		})
		if err == nil && pass == 1 && len(warned) > maxWalkWarnings {
			fmt.Fprintf(stderr, "pathshape: warning: skipped %d additional unreadable entries\n", len(warned)-maxWalkWarnings)
		}
		return err
	}
}

func parseListing(r io.Reader, format string, nullDelim bool, prefix string, notes *scanNotes, yield func(string, int64) error) error {
	br := bufio.NewReaderSize(r, 64*1024)
	if hdr, err := br.Peek(2); err == nil && hdr[0] == 0x1f && hdr[1] == 0x8b {
		gz, err := gzip.NewReader(br)
		if err != nil {
			return fmt.Errorf("open gzip stream: %w", err)
		}
		defer gz.Close()
		r = gz
	} else {
		r = br
	}
	if nullDelim {
		return parseNullDelimited(r, format, prefix, notes, yield)
	}
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 64*1024), maxListingLineBytes)
	mode := format
	lineNo := 0
	var held []heldLine
	emitLine := func(m, l string, ln int) error {
		key, size, skip, err := parseLine(m, l)
		if err != nil {
			if format == "auto" {
				return fmt.Errorf("line %d (auto-detected %s; pass --input to override): %w", ln, m, err)
			}
			return fmt.Errorf("line %d (%s): %w", ln, m, err)
		}
		if skip {
			return nil
		}
		if m == "paths" {
			key = normalizeKey(key)
		}
		if notes != nil {
			notes.seenEntries++
			notes.dotSlash = notes.dotSlash || strings.HasPrefix(key, "./")
		}
		if prefix != "" && !strings.HasPrefix(key, prefix) {
			return nil
		}
		return yield(key, size)
	}
	emitHeld := func() error {
		if len(held) == 0 {
			return nil
		}
		mode = "paths"
		for _, h := range held {
			if err := emitLine(mode, h.text, h.no); err != nil {
				return err
			}
		}
		held = nil
		return nil
	}
	for scanner.Scan() {
		lineNo++
		line := strings.TrimSuffix(scanner.Text(), "\r")
		if lineNo == 1 {
			line = strings.TrimPrefix(line, "\uFEFF")
		}
		if line == "" {
			continue
		}
		if mode == "auto" {
			if isS3HumanReadableLine(line) {
				return fmt.Errorf("line %d: aws s3 ls --human-readable output is not supported (re-run without --human-readable)", lineNo)
			}
			detected := detectLineFormat(line)
			if detected == "paths" {
				held = append(held, heldLine{line, lineNo})
				if len(held) == autoDetectLines {
					if err := emitHeld(); err != nil {
						return err
					}
				}
				continue
			}
			comments, err := settleLeading(held, detected, lineNo)
			if err != nil {
				return err
			}
			if notes != nil {
				notes.comments = comments
			}
			mode, held = detected, nil
		}
		if err := emitLine(mode, line, lineNo); err != nil {
			return err
		}
	}
	if err := scanner.Err(); err != nil {
		if errors.Is(err, bufio.ErrTooLong) {
			return fmt.Errorf("listing line %d exceeds maximum length (%d bytes)", lineNo+1, maxListingLineBytes)
		}
		return err
	}
	return emitHeld()
}

// parseNullDelimited reads NUL-delimited records: paths, or with format
// size-key or key-size a size and a path that a tab separates, where the path
// may hold tabs and newlines.
func parseNullDelimited(r io.Reader, format, prefix string, notes *scanNotes, yield func(string, int64) error) error {
	br := bufio.NewReaderSize(r, 64*1024)
	first := true
	var records int64
	singleHasNewline := false
	for {
		rec, err := br.ReadString(0)
		if len(rec) > 0 {
			terminated := strings.HasSuffix(rec, "\x00")
			key := strings.TrimSuffix(rec, "\x00")
			if first {
				key = strings.TrimPrefix(key, "\uFEFF")
				first = false
			}
			if key != "" {
				records++
				if records == 1 && !terminated && strings.ContainsRune(key, '\n') {
					singleHasNewline = true
				}
				size := pathshape.UnknownLength
				if format == "size-key" || format == "key-size" {
					var perr error
					if key, size, _, perr = parseLine(format, key); perr != nil {
						return fmt.Errorf("record %d (%s): %w", records, format, perr)
					}
				} else {
					key = normalizeKey(key)
				}
				if notes != nil {
					notes.seenEntries++
					notes.dotSlash = notes.dotSlash || strings.HasPrefix(key, "./")
				}
				if prefix == "" || strings.HasPrefix(key, prefix) {
					if err := yield(key, size); err != nil {
						return err
					}
				}
			}
		}
		if errors.Is(err, io.EOF) {
			if notes != nil && records == 1 && singleHasNewline {
				notes.nullNewline = true
			}
			return nil
		}
		if err != nil {
			return err
		}
	}
}

// isS3HumanReadableLine detects lines emitted by "aws s3 ls --human-readable",
// such as "2026-01-02 03:04:05   12.3 KiB path/to/file".
func isS3HumanReadableLine(line string) bool {
	if len(line) < 28 || line[4] != '-' || line[7] != '-' || line[10] != ' ' || line[13] != ':' || line[16] != ':' || line[19] != ' ' {
		return false
	}
	if !isASCIIDigits(line[0:4]) || !isASCIIDigits(line[5:7]) || !isASCIIDigits(line[8:10]) ||
		!isASCIIDigits(line[11:13]) || !isASCIIDigits(line[14:16]) || !isASCIIDigits(line[17:19]) {
		return false
	}
	rest := strings.TrimLeft(line[20:], " ")
	numStr, afterNum, ok := strings.Cut(rest, " ")
	if !ok || numStr == "" {
		return false
	}
	if whole, frac, hasDot := strings.Cut(numStr, "."); hasDot {
		if !isASCIIDigits(whole) || !isASCIIDigits(frac) {
			return false
		}
	} else if !isASCIIDigits(numStr) {
		return false
	}
	unit, key, ok := strings.Cut(strings.TrimLeft(afterNum, " "), " ")
	if !ok || key == "" {
		return false
	}
	switch unit {
	case "Bytes", "KiB", "MiB", "GiB", "TiB", "PiB":
		return true
	default:
		return false
	}
}

func normalizeKey(key string) string {
	return strings.TrimPrefix(key, "./")
}

func detectLineFormat(line string) string {
	if line == "#" || strings.HasPrefix(line, "# ") {
		return "paths"
	}
	if strings.HasPrefix(strings.TrimLeft(line, " "), "PRE ") {
		return "s3-ls"
	}
	if _, _, ok := parseS3LSLine(line); ok {
		return "s3-ls"
	}
	if left, _, ok := strings.Cut(line, "\t"); ok {
		if _, err := strconv.ParseInt(strings.Trim(left, " "), 10, 64); err == nil {
			return "size-key"
		}
		if i := strings.LastIndexByte(line, '\t'); i >= 0 {
			if _, err := strconv.ParseInt(strings.Trim(line[i+1:], " "), 10, 64); err == nil {
				return "key-size"
			}
		}
	}
	return "paths"
}

func parseLine(mode, line string) (key string, size int64, skip bool, err error) {
	switch mode {
	case "paths":
		return line, pathshape.UnknownLength, false, nil
	case "size-key":
		left, right, ok := strings.Cut(line, "\t")
		if !ok {
			return "", 0, false, errors.New("expected <size>\\t<key>")
		}
		n, err := strconv.ParseInt(strings.Trim(left, " "), 10, 64)
		if err != nil {
			return "", 0, false, fmt.Errorf("invalid size %q: %w", left, err)
		}
		return right, n, false, nil
	case "key-size":
		// The size follows the last tab, as the key may hold others.
		i := strings.LastIndexByte(line, '\t')
		if i < 0 {
			return "", 0, false, errors.New("expected <key>\\t<size>")
		}
		left, right := line[:i], line[i+1:]
		n, err := strconv.ParseInt(strings.Trim(right, " "), 10, 64)
		if err != nil {
			return "", 0, false, fmt.Errorf("invalid size %q: %w", right, err)
		}
		return left, n, false, nil
	case "s3-ls":
		trimmed := strings.TrimLeft(line, " ")
		if strings.HasPrefix(trimmed, "PRE ") || strings.HasPrefix(trimmed, "Total Objects:") || strings.HasPrefix(trimmed, "Total Size:") {
			return "", 0, true, nil
		}
		if isS3HumanReadableLine(line) {
			return "", 0, false, errors.New("aws s3 ls --human-readable output is not supported (re-run without --human-readable)")
		}
		k, n, ok := parseS3LSLine(line)
		if !ok {
			return "", 0, false, errors.New("expected aws s3 ls format: YYYY-MM-DD HH:MM:SS <size> <key>")
		}
		return k, n, false, nil
	default:
		return "", 0, false, fmt.Errorf("unknown input mode %q", mode)
	}
}

func isASCIIDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := range len(s) {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// parseS3LSLine parses lines of the form "2026-01-02 03:04:05      12345 path/to/file".
func parseS3LSLine(line string) (string, int64, bool) {
	// Date (10) + space + time (8) + at least one space.
	if len(line) < 22 || line[4] != '-' || line[7] != '-' || line[10] != ' ' || line[13] != ':' || line[16] != ':' || line[19] != ' ' {
		return "", 0, false
	}
	if !isASCIIDigits(line[0:4]) || !isASCIIDigits(line[5:7]) || !isASCIIDigits(line[8:10]) ||
		!isASCIIDigits(line[11:13]) || !isASCIIDigits(line[14:16]) || !isASCIIDigits(line[17:19]) {
		return "", 0, false
	}
	rest := strings.TrimLeft(line[20:], " ")
	sp := strings.IndexByte(rest, ' ')
	if sp <= 0 {
		return "", 0, false
	}
	n, err := strconv.ParseInt(rest[:sp], 10, 64)
	if err != nil || n < 0 {
		return "", 0, false
	}
	key := rest[sp+1:]
	if key == "" {
		return "", 0, false
	}
	return key, n, true
}
