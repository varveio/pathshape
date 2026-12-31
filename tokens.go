// Copyright 2026 Varve Systems Ltd
// SPDX-License-Identifier: Apache-2.0

package pathshape

import (
	"iter"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Internal shapes use NUL followed by a single-byte capture kind code. Add
// rejects literal NUL bytes in input keys.
const mark = "\x00"

// Capture kind byte codes embedded after mark in internal shape strings.
// Wire JSON encodes these via named strings in rules_json.go.
const (
	kindCounter        byte = 'n' // multi-digit ASCII counter (and 14-digit timestamp candidates)
	kindIsolatedDigit  byte = 'i' // isolated single ASCII digit (including single bracketed digit)
	kindYear           byte = 'y' // 4-digit year in 1900..2199
	kindDateISO        byte = 'd' // YYYY-MM-DD calendar date
	kindDateCompact    byte = 'D' // YYYYMMDD calendar date
	kindISOTimestamp   byte = 't' // ISO-8601 UTC/offset timestamp
	kindLocalTimestamp byte = 'l' // compact local timestamp (YYYYMMDD-HHMMSS)
	kindHexShard       byte = 's' // short fixed-width hex shard directory
	kindHexID          byte = 'h' // >=8-char hex identifier with at least one digit
	kindCommitHex      byte = 'g' // Git-style commit hash hex identifier
	kindUUID           byte = 'u' // canonical 36-char UUID
	kindPartition      byte = 'p' // Hive key=value partition segment
	kindCategory       byte = 'w' // categorical sibling directory name
	kindFolderMember   byte = 'f' // repeated-folder member directory name
	kindRelativePath   byte = 'r' // relative path tail under a repeated folder
	kindShortCode      byte = 'c' // fixed short code
	kindHyphenCode     byte = 'e' // hyphen-delimited short uppercase code
	// Provisional and secondary-reading codes:
	//   oneDigit   = 'j' (embedded single-digit run)
	//   prefixCode = 'a' (2-4 uppercase letters before 4+ digits)
	//   upperCode  = 'C' (delimited 3-letter uppercase code)
	//   idKind     = 'k' (corroborated fixed-width opaque ID, defined in token_reading.go)
	kindNumberRoute byte = 'q' // normalized route placeholder for numeric kinds
)

// Compile-time mark+kind strings for shape construction and matching.
const (
	markCounter      = mark + string(kindCounter)
	markYear         = mark + string(kindYear)
	markDateISO      = mark + string(kindDateISO)
	markDateCompact  = mark + string(kindDateCompact)
	markHexShard     = mark + string(kindHexShard)
	markHexID        = mark + string(kindHexID)
	markUUID         = mark + string(kindUUID)
	markPartition    = mark + string(kindPartition)
	markCategory     = mark + string(kindCategory)
	markFolderMember = mark + string(kindFolderMember)
	markRelativePath = mark + string(kindRelativePath)
	markNumberRoute  = mark + string(kindNumberRoute)
)

// capture is one capture of a shape: the literal text before it, its
// kind, and the shape after it.
type capture struct {
	literal string
	kind    byte
	rest    string
}

// captures yields the captures of shape in order, with their index. A
// mark that ends the shape, with no kind, ends the captures.
func captures(shape string) iter.Seq2[int, capture] {
	return func(yield func(int, capture) bool) {
		for k := 0; ; k++ {
			at := strings.IndexByte(shape, 0)
			if at < 0 || at+1 == len(shape) {
				return
			}
			c := capture{shape[:at], shape[at+1], shape[at+2:]}
			if !yield(k, c) {
				return
			}
			shape = c.rest
		}
	}
}

type part struct {
	shape  string
	values []string
}

func digit(c byte) bool { return c >= '0' && c <= '9' }

func letter(c byte) bool { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' }

func alnum(c byte) bool { return letter(c) || digit(c) }

func hex(c byte) bool { return digit(c) || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F' }

func digits(s string) bool {
	if s == "" {
		return false
	}
	for i := range len(s) {
		if !digit(s[i]) {
			return false
		}
	}
	return true
}

func uppercase(s string) bool {
	if len(s) == 0 {
		return false
	}
	for i := range len(s) {
		if s[i] < 'A' || s[i] > 'Z' {
			return false
		}
	}
	return true
}

// Hive writers use a UUID inside each output part name.
func uuid(s string) bool {
	if len(s) < 36 {
		return false
	}
	for i := 0; i < 36; i++ {
		switch i {
		case 8, 13, 18, 23:
			if s[i] != '-' {
				return false
			}
		default:
			if !hex(s[i]) {
				return false
			}
		}
	}
	return true
}

// These names identify a dataset even in directories with many other
// same-extension files. They may still repeat below a variable directory.
func descriptor(stem string) bool {
	if len(stem) < len("README") || len(stem) > len("dataset_description") {
		return false
	}
	for _, name := range vocabulary.descriptors {
		if strings.EqualFold(stem, name) {
			return true
		}
	}
	return false
}

// validYear reports whether s is a four-digit calendar year in 1900..2199.
func validYear(s string) bool {
	return len(s) == 4 && digits(s) && s >= "1900" && s <= "2199"
}

// validCalendarDate reports whether (y, m, d) is a real Gregorian calendar
// date, rejecting impossible dates such as February 31 or non-leap February 29.
func validCalendarDate(y, m, d int) bool {
	if m < 1 || m > 12 || d < 1 {
		return false
	}
	days := [...]int{0, 31, 28, 31, 30, 31, 30, 31, 31, 30, 31, 30, 31}
	if m == 2 && (y%4 == 0 && (y%100 != 0 || y%400 == 0)) {
		return d <= 29
	}
	return d <= days[m]
}

// validDate reports whether s is a valid Gregorian date written as YYYY-MM-DD
// or YYYYMMDD within validYear.
func validDate(s string) bool {
	var ys, ms, ds string
	switch len(s) {
	case 8:
		ys, ms, ds = s[:4], s[4:6], s[6:]
	case 10:
		if s[4] != '-' || s[7] != '-' {
			return false
		}
		ys, ms, ds = s[:4], s[5:7], s[8:]
	default:
		return false
	}
	if !validYear(ys) || !digits(ms) || !digits(ds) {
		return false
	}
	y := int(ys[0]-'0')*1000 + int(ys[1]-'0')*100 + int(ys[2]-'0')*10 + int(ys[3]-'0')
	m := int(ms[0]-'0')*10 + int(ms[1]-'0')
	d := int(ds[0]-'0')*10 + int(ds[1]-'0')
	return validCalendarDate(y, m, d)
}

// hexID reports whether token is eight or more hexadecimal characters.
// Unlike hexIDWithDigit, this allows all-letter tokens so suffix rejection,
// Git commit checks, and already-corroborated ID fields (idValueType) accept
// pure hex-letter strings.
func hexID(token string) bool {
	if len(token) < 8 {
		return false
	}
	for i := range len(token) {
		if !hex(token[i]) {
			return false
		}
	}
	return true
}

// Keep known Parquet codecs and compressed log extensions together.
func suffix(s string) string {
	for _, x := range vocabulary.parquet {
		if strings.HasSuffix(s, x) {
			return x
		}
	}
	last := func(s string) string {
		i := strings.LastIndexByte(s, '.')
		if i <= 0 || len(s)-i > 9 || i == len(s)-1 || digits(s[i+1:]) {
			return ""
		}
		for j := i + 1; j < len(s); j++ {
			if !alnum(s[j]) {
				return ""
			}
		}
		token := s[i+1:]
		if i >= 3 && s[i-3] == ':' && strings.HasSuffix(token, "Z") && digits(token[:len(token)-1]) {
			return ""
		}
		if hexID(token) || len(token) >= 6 && strings.IndexFunc(token, func(r rune) bool { return r >= '0' && r <= '9' }) >= 0 {
			return ""
		}
		return s[i:]
	}
	x := last(s)
	if slices.Contains(vocabulary.compression, x) {
		return last(s[:len(s)-len(x)]) + x
	}
	return x
}

// numericTuple recognizes the remaining coordinates of a dotted decimal leaf.
func numericTuple(tail string) bool {
	if !strings.HasPrefix(tail, ".") {
		return false
	}
	for value := range strings.SplitSeq(tail[1:], ".") {
		if !digits(value) {
			return false
		}
	}
	return true
}

// Crawl shards, dotted Maven versions and spaced track numbers can vary in width.
// So can one number of a pair joined by an underscore or a hyphen, such as
// the rank and the shard in a checkpoint file named __7_15.distcp.
func shortDecimal(s string, start, end int, dir bool) bool {
	if start > 0 && (s[start-1] == '.' && start >= 2 && digit(s[start-2]) || s[start-1] == ' ') || end < len(s) && s[end] == '.' && (dir || end+1 < len(s) && digit(s[end+1])) {
		return true
	}
	if dir {
		return false
	}
	if start == 0 {
		return numericTuple(s[end:])
	}
	if start >= 2 && (s[start-1] == '_' || s[start-1] == '-') && digit(s[start-2]) {
		return true
	}
	return end+1 < len(s) && (s[end] == '_' || s[end] == '-') && digit(s[end+1])
}

func trailingDirectoryCounter(s string, start, end int, dir bool) bool {
	return dir && start > 1 && end == len(s) && (s[start-1] == '_' || s[start-1] == '-')
}

// delimiter reports whether c separates the tokens of a name. Besides the usual
// separators it takes the ASCII punctuation that writers put before a counter,
// as in attempt=1.log or build+12.zip, the braces of names such as item-{01}.bin,
// and a backslash, as in the Windows path logs\01.dat that is one name.
func delimiter(c byte) bool {
	switch c {
	case ' ', '_', '-', '.', '=', '@', '+', '~', ',', '#', '{', '}', '\\':
		return true
	}
	return false
}

func asciiLetters(s string) bool {
	for i := range len(s) {
		if !letter(s[i]) {
			return false
		}
	}
	return len(s) > 0
}

// bracketCounter recognizes a space-preceded parenthesized or bracketed
// decimal counter in a filename, such as "Report (1).pdf" or "doc [12].txt",
// while leaving attached brackets like "run(001)" or "a[1]-00.dat" and
// directory titles like "Glass Orchard (2022)" literal.
func bracketCounter(s string, i, end int) (numStart, numEnd, next int, kind byte) {
	var closeByte byte
	if s[i] == '(' {
		closeByte = ')'
	} else {
		closeByte = ']'
	}
	j := i + 1
	for j < end && digit(s[j]) {
		j++
	}
	if j == i+1 || j >= end || s[j] != closeByte {
		return 0, 0, i, 0
	}
	after := j + 1
	if after < end && !delimiter(s[after]) {
		return 0, 0, i, 0
	}
	tok := s[i+1 : j]
	switch {
	case validDate(tok):
		return i + 1, j, after, kindDateCompact
	case validYear(tok):
		return i + 1, j, after, kindYear
	case len(tok) >= 2:
		return i + 1, j, after, kindCounter
	default:
		return i + 1, j, after, kindIsolatedDigit
	}
}

type tokenBuffer struct {
	shape     []byte
	values    []string
	lastShape string
}

func scanSegment(s string, dir bool) part {
	var scratch tokenBuffer
	return scratch.scan(s, dir)
}

// File and folder names, such as Hive part files and run folders, may
// hold a whole UUID between other tokens.
func uuidToken(s string, start, end int) bool {
	stop := start + 36
	return stop <= end && uuid(s[start:stop]) && (stop == end || delimiter(s[stop]))
}

// hexIDWithDigit recognizes an eight-or-more-character hexadecimal identifier
// containing at least one digit. Requiring a digit drops ~0.04% of random
// 8-char all-letter hex IDs (such as CloudFront logs) so plain words like
// deadbeef and cafebabe stay literal.
func hexIDWithDigit(token string) bool {
	return hexID(token) && strings.ContainsAny(token, "0123456789")
}

// Hive partition keys carry their own field names.
func partition(s string) (part, bool) {
	k, v, ok := strings.Cut(s, "=")
	if !ok || k == "" || !letter(k[0]) && k[0] != '_' {
		return part{}, false
	}
	for i := 1; i < len(k); i++ {
		if !alnum(k[i]) && k[i] != '_' && k[i] != '-' {
			return part{}, false
		}
	}
	if v == "" {
		return part{shape: s}, true
	}
	return part{k + "=" + markPartition, []string{v}}, true
}

// Calendar prefixes, crawl coordinates and content-addressed directories.
func wholeDirectory(s string) (part, bool) {
	if p, ok := partition(s); ok {
		return p, true
	}
	var shape string
	switch {
	case len(s) == 36 && uuid(s):
		shape = markUUID
	case len(s) == 10 && validDate(s):
		shape = markDateISO
	case validDate(s):
		shape = markDateCompact
	case validYear(s):
		shape = markYear
	case digits(s):
		shape = markCounter
	case hexIDWithDigit(s) && prefixedCounter(s) == 0:
		shape = markHexID
	default:
		return part{}, false
	}
	return part{shape, []string{s}}, true
}

func (buf *tokenBuffer) scan(s string, dir bool) part {
	if dir {
		if p, ok := wholeDirectory(s); ok {
			return p
		}
	}
	p, hasCommit := buf.scanTokens(s, dir, false, false)
	// A commit is read only in a folder name that already has a field, so
	// whether a name may join a category of literal names stays as it was.
	if hasCommit && len(p.values) != 0 {
		p, _ = buf.scanTokens(s, dir, true, false)
	}
	return p
}

// scanDirOneDigit scans a directory name with provisional trailing single-digit
// counters enabled (e.g. day1, chr1, RUN0). It is called only when sibling
// evidence or a rule shape contains a numeric route beside literal text.
func (buf *tokenBuffer) scanDirOneDigit(s string) part {
	if p, ok := wholeDirectory(s); ok {
		return p
	}
	p, hasCommit := buf.scanTokens(s, true, false, true)
	if hasCommit && len(p.values) != 0 {
		p, _ = buf.scanTokens(s, true, true, true)
	}
	return p
}

// commitToken recognizes a full Git object name, 40 or 64 hexadecimal
// digits, such as the commit in results-68b9930a74962f3c42eee71f51e6dd2646269199.
func commitToken(tok string) bool {
	return (len(tok) == 40 || len(tok) == 64) && hexID(tok)
}

// scanTokens scans s after the whole-name forms. hasCommit reports whether
// a folder name s holds a commit (commitToken). With commits the commit is
// a capture; without, its digits are read as in any other word. With
// dirOneDigit, trailing single digits after a directory word emit oneDigit.
func (buf *tokenBuffer) scanTokens(s string, dir, commits, dirOneDigit bool) (p part, hasCommit bool) {
	end := len(s)
	if !dir {
		end -= len(suffix(s))
	}
	out := buf.shape[:0]
	clear(buf.values) // A shorter leaf must release references into older input blocks.
	vs := buf.values[:0]
	last := 0
	emit := func(a, b int, t byte) {
		out = append(out, s[last:a]...)
		out = append(out, 0, t)
		vs = append(vs, s[a:b])
		last = b
	}
	for i := 0; i < end; {
		if delimiter(s[i]) {
			i++
			continue
		}
		if uuidToken(s, i, end) {
			emit(i, i+36, kindUUID)
			i += 36
			continue
		}
		if j, kind := calendarToken(s, i, end); j > i {
			emit(i, j, kind)
			i = j
			continue
		}
		if j, kind := decimalToken(s, i, end, dir); j > i {
			if kind != 0 {
				emit(i, j, kind)
			}
			i = j
			continue
		}
		if !dir && i > 0 && s[i-1] == ' ' && (s[i] == '(' || s[i] == '[') {
			if a, b, next, kind := bracketCounter(s, i, end); kind != 0 {
				emit(a, b, kind)
				i = next
				continue
			}
		}
		j := i
		valid := true
		asciiOnly := true
		for j < end && !delimiter(s[j]) {
			if s[j] < utf8.RuneSelf {
				valid = valid && alnum(s[j])
				j++
				continue
			}
			asciiOnly = false
			r, size := utf8.DecodeRuneInString(s[j:end])
			valid = valid && r != utf8.RuneError && (unicode.IsLetter(r) || unicode.IsDigit(r))
			j += size
		}
		if !valid {
			i = j
			continue
		}
		tok := s[i:j]
		commit := dir && asciiOnly && commitToken(tok)
		hasCommit = hasCommit || commit
		switch {
		case !dir && asciiOnly && hexIDWithDigit(tok) && prefixedCounter(tok) == 0:
			emit(i, j, kindHexID)
		case commit && commits:
			emit(i, j, kindCommitHex)
		case !dir && asciiOnly && i > 0 && s[i-1] == '-' && (j == end || s[j] == '-') && len(tok) <= 3 && asciiLetters(tok):
			emit(i, j, kindHyphenCode)
		case !dir && asciiOnly && (i > 0 || j < end) && len(tok) == 3 && uppercase(tok):
			emit(i, j, upperCode)
		default:
			if asciiOnly {
				if prefix := prefixedCounter(tok); prefix > 0 {
					emit(i, i+prefix, prefixCode)
					emit(i+prefix, j, kindCounter)
					break
				}
			}
			embeddedCounters(s, i, j, dir, asciiOnly, dirOneDigit, emit)
		}
		i = j
	}
	if len(vs) == 0 {
		return part{shape: s}, hasCommit
	}
	out = append(out, s[last:]...)
	buf.shape, buf.values = out, vs
	if string(out) != buf.lastShape {
		buf.lastShape = string(out)
	}
	return part{buf.lastShape, vs}, hasCommit
}

// Backup dates and ISO timestamps may span multiple separator-delimited tokens.
func calendarToken(s string, i, end int) (int, byte) {
	if i+15 <= end && s[i+8] == '-' && digits(s[i:i+8]) && digits(s[i+9:i+15]) && (i+15 == end || delimiter(s[i+15])) {
		if _, ok := parsedTimestamp(s[i : i+15]); ok {
			return i + 15, kindLocalTimestamp
		}
	}
	if i+14 <= end && s[i+8] == 'T' && digits(s[i:i+8]) {
		for _, width := range [...]int{14, 16} {
			j := i + width
			if j <= end && s[j-1] == 'Z' && (j == end || delimiter(s[j])) {
				if _, ok := parsedTimestamp(s[i:j]); ok {
					return j, kindISOTimestamp
				}
			}
		}
	}
	if i+10 <= end && s[i+4] == '-' && validDate(s[i:i+10]) {
		j := i + 10
		if j+9 <= end && s[j] == 'T' && s[j+3] == ':' && s[j+6] == ':' && digits(s[j+1:j+3]) && digits(s[j+4:j+6]) && digits(s[j+7:j+9]) && s[j+1:j+3] <= "23" && s[j+4:j+6] <= "59" && s[j+7:j+9] <= "59" {
			j += 9
			if j < end && s[j] == '.' {
				k := j + 1
				for k < end && digit(s[k]) {
					k++
				}
				if k > j+1 {
					j = k
				}
			}
			if j < end && s[j] == 'Z' {
				j++
			} else if j+6 <= end && (s[j] == '-' || s[j] == '+') && s[j+3] == ':' && digits(s[j+1:j+3]) && digits(s[j+4:j+6]) && s[j+1:j+3] <= "23" && s[j+4:j+6] <= "59" {
				j += 6
			}
		}
		if j == end || delimiter(s[j]) {
			kind := kindDateISO
			if j-i >= 20 {
				if _, err := time.Parse(time.RFC3339, s[i:j]); err == nil {
					kind = kindISOTimestamp
				}
			}
			return j, kind
		}
	}
	return i, 0
}

// Decimal tokens cover crawl coordinates, Maven versions and compact log dates.
func decimalToken(s string, i, end int, dir bool) (int, byte) {
	if digit(s[i]) {
		j := i + 1
		for j < end && digit(s[j]) {
			j++
		}
		if j == end || delimiter(s[j]) {
			tok := s[i:j]
			switch {
			case !dir && validDate(tok):
				return j, kindDateCompact
			case !dir && validYear(tok):
				return j, kindYear
			case len(tok) >= 2 || shortDecimal(s, i, j, dir):
				return j, kindCounter
			case i > 0 && (!dir && delimiter(s[i-1]) || trailingDirectoryCounter(s, i, j, dir)):
				return j, kindIsolatedDigit
			case !dir:
				// A one-digit name, or one that begins a file name: a
				// counter that discovery pins until siblings vary it.
				return j, oneDigit
			}
			return j, 0
		}
	}
	return i, 0
}

// prefixedCounter returns the prefix length when tok is two to four uppercase
// ASCII letters followed by at least four ASCII digits (total length at most
// 16), such as sample, order, or region-prefixed numeric IDs (HG00096,
// ERR000020, US00001, INV0001). Discovery spells the prefix literally unless
// sibling names corroborate multiple prefixes with varying counters.
func prefixedCounter(tok string) int {
	if len(tok) < 6 || len(tok) > 16 {
		return 0
	}
	n := 0
	for n < len(tok) && n < 4 && tok[n] >= 'A' && tok[n] <= 'Z' {
		n++
	}
	if n < 2 || len(tok)-n < 4 || !digits(tok[n:]) {
		return 0
	}
	return n
}

// Provisional scan capture kinds. Discovery spells each in a rule literally
// until sibling evidence opens it, and the relative shapes of repeated folders
// read all provisional captures literally (spellProvisional).
const (
	// oneDigit is a one-digit number at the start of a file name or as the one
	// run of digits in a word.
	oneDigit = 'j'
	// prefixCode is the uppercase letter prefix of a prefixedCounter token.
	prefixCode = 'a'
	// upperCode is a delimited three-letter uppercase code inside a
	// multi-token file name.
	upperCode = 'C'
)

func provisionalKind(k byte) bool {
	return k == oneDigit || k == prefixCode || k == upperCode
}

func hasProvisional(shape string) bool {
	for i := 0; i+1 < len(shape); i++ {
		if shape[i] == 0 {
			if provisionalKind(shape[i+1]) {
				return true
			}
			i++
		}
	}
	return false
}

func hasOneDigit(shape string) bool {
	for i := 0; i+1 < len(shape); i++ {
		if shape[i] == 0 {
			if shape[i+1] == oneDigit {
				return true
			}
			i++
		}
	}
	return false
}

func countProvisional(shape string) int {
	n := 0
	for i := 0; i+1 < len(shape); i++ {
		if shape[i] == 0 {
			if provisionalKind(shape[i+1]) {
				n++
			}
			i++
		}
	}
	return n
}

// oneDigitRun reports whether tok holds one run of digits. It stops at
// the second.
func oneDigitRun(tok string) bool {
	runs := 0
	for i := range len(tok) {
		if digit(tok[i]) && (i == 0 || !digit(tok[i-1])) {
			runs++
			if runs > 1 {
				return false
			}
		}
	}
	return runs == 1
}

// shortLowerStem reports whether s is 1..5 lowercase letters (ASCII fast path
// when asciiOnly is true, Unicode non-uppercase letters otherwise).
func shortLowerStem(s string, asciiOnly bool) bool {
	if asciiOnly {
		if len(s) == 0 || len(s) > 5 {
			return false
		}
		for i := range len(s) {
			if s[i] < 'a' || s[i] > 'z' {
				return false
			}
		}
		return true
	}
	n := 0
	for _, r := range s {
		n++
		if n > 5 || !unicode.IsLetter(r) || unicode.IsUpper(r) {
			return false
		}
	}
	return n > 0
}

// Checkpoints and chromosome filenames attach counters to short stems.
func embeddedCounters(s string, i, j int, dir, asciiOnly, dirOneDigit bool, emit func(int, int, byte)) {
	// Lazy single-digit-run check: only computed if a 1-digit run is actually seen.
	singleChecked := false
	single := false
	for h := i; h < j; {
		if !digit(s[h]) {
			h++
			continue
		}
		k := h + 1
		for k < j && digit(s[k]) {
			k++
		}
		if k-h >= 2 {
			emit(h, k, kindCounter)
			h = k
			continue
		}
		// Pool a trailing one-digit token after a short lowercase stem in filenames.
		if !dir && k == j && h > i && shortLowerStem(s[i:h], asciiOnly) {
			emit(h, k, kindCounter)
			h = k
			continue
		}
		if dir && !dirOneDigit {
			h = k
			continue
		}
		if !singleChecked {
			singleChecked = true
			// In a folder name a short hex token (3f, a1b) is no word and a
			// counter, unless its one digit follows its letters (d1).
			single = oneDigitRun(s[i:j]) && (!dir || !shortHex(s[i:j]) || h > i && k == j)
		}
		if single {
			// One digit in a word (M1, R8, IW2, res1km, or with dirOneDigit
			// day1, chr1, 4ppm, prmax1day): a counter that discovery pins until
			// siblings vary it (files) or show wider multi-digit siblings.
			emit(h, k, oneDigit)
		}
		h = k
	}
}

// Literal vocabularies used by discovery and presentation.
var vocabulary = struct {
	descriptors, parquet, compression []string
}{
	descriptors: []string{"README", "LICENSE", "COPYING", "manifest", "dataset_config", "dataset_description"},
	parquet:     []string{".snappy.parquet", ".zstd.parquet", ".gz.parquet", ".lz4.parquet"},
	compression: []string{".gz", ".zst", ".bz2", ".xz", ".snappy"},
}
