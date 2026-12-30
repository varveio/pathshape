// Copyright 2026 Varve Systems Ltd
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/varveio/pathshape/internal/termtext"
)

// Names come from whoever wrote the files, so nothing that a terminal acts on
// may reach one, and a suggested command must still name the folder.
func TestCLIEscapesNames(t *testing.T) {
	for name, want := range map[string]string{
		"plain/a-1":       "plain/a-1",
		"two words":       "'two words'",
		"it's":            `'it'\''s'`,
		"写真 1":            "'写真 1'",
		"a\x1b[31m'\\b\n": `$'a\033[31m\'\\b\012'`,
		"a\u202eb":        `$'a\342\200\256b'`,
		"a\xffb":          `$'a\377b'`,
		"a\x1bab":         `$'a\033ab'`,
	} {
		if got := shellQuoteArg(name); got != want || !termtext.Clean(got) {
			t.Errorf("shellQuoteArg(%q) = %s, want %s", name, got, want)
		}
	}
	if bash, err := exec.LookPath("bash"); err == nil && runtime.GOOS != "windows" {
		for _, name := range []string{"a\x1b[31m'\\b\n", "a\u202eb 写", "a\xffb\x07", "a\x1bab"} {
			got, err := exec.Command(bash, "-c", "printf %s "+shellQuoteArg(name)).Output()
			if err != nil || string(got) != name {
				t.Errorf("bash reads %s as %q, want %q (%v)", shellQuoteArg(name), got, name, err)
			}
		}
	}

	var out, errBuf bytes.Buffer
	if code := run(context.Background(), []string{"missing\x1b[31m"}, nil, &out, &errBuf); code != exitError {
		t.Fatalf("exit=%d", code)
	}
	if strings.Contains(errBuf.String(), "\x1b") || !strings.Contains(errBuf.String(), `missing\u{1B}[31m`) {
		t.Fatalf("stderr=%q", errBuf.String())
	}

	// A pipe gets the names as they are, and is told of one on several lines.
	in := "a/f-1.txt\x00a/f-2.txt\x00a/f-3.txt\x00a/f-4.txt\x00odd\x1b[2J\nname\x00"
	out.Reset()
	errBuf.Reset()
	if code := run(context.Background(), []string{"-0", "--outside"}, strings.NewReader(in), &out, &errBuf); code != exitOK || out.String() != "odd\x1b[2J\nname\x00" {
		t.Fatalf("exit=%d out=%q stderr=%s", code, out.String(), errBuf.String())
	}

	// A terminal gets escaped names even with -0.
	origIsCharDevice := isCharDevice
	isCharDevice = func(stream any) bool { return stream == &out }
	defer func() { isCharDevice = origIsCharDevice }()
	out.Reset()
	errBuf.Reset()
	if code := run(context.Background(), []string{"-0", "--outside"}, strings.NewReader(in), &out, &errBuf); code != exitOK {
		t.Fatalf("tty -0 --outside exit=%d stderr=%s", code, errBuf.String())
	}
	if strings.Contains(out.String(), "\x1b") || out.String() != `odd\u{1B}[2J\u{A}name`+"\x00" {
		t.Fatalf("tty -0 --outside out=%q, want escaped name", out.String())
	}

	// It gets them as the report writes them.
	odd := "a/f-1.txt\na/f-2.txt\na/f-3.txt\na/f-4.txt\nodd /f\\x{1}.dat\n"
	const written = `odd\u{20}/f\\x\{1\}.dat`
	for _, args := range [][]string{{"--outside"}, {"--show-outside", "5"}} {
		out.Reset()
		errBuf.Reset()
		if code := run(context.Background(), args, strings.NewReader(odd), &out, &errBuf); code != exitOK || !strings.Contains(out.String(), written) {
			t.Errorf("%v: exit=%d, no %s in %q, stderr=%s", args, code, written, out.String(), errBuf.String())
		}
	}
	isCharDevice = origIsCharDevice

	if runtime.GOOS == "windows" {
		return
	}
	dir := t.TempDir()
	for _, name := range []string{"f-1.txt", "f-2.txt", "f-3.txt", "f-4.txt", "odd\x1b[2J\nname"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o644); err != nil {
			t.Skip("the file system refuses the name:", err)
		}
	}
	out.Reset()
	errBuf.Reset()
	if code := run(context.Background(), []string{"--outside", dir}, nil, &out, &errBuf); code != exitOK || out.String() != "odd\x1b[2J\nname\n" || !strings.Contains(errBuf.String(), "use -0") {
		t.Fatalf("exit=%d out=%q stderr=%q", code, out.String(), errBuf.String())
	}

	// Skipping an unreadable subdirectory escapes its name on stderr.
	if os.Geteuid() != 0 {
		blocked := filepath.Join(dir, "locked\\\x1b[31m")
		if err := os.Mkdir(blocked, 0o000); err == nil {
			defer os.Chmod(blocked, 0o755)
			out.Reset()
			errBuf.Reset()
			if code := run(context.Background(), []string{"--json", dir}, nil, &out, &errBuf); code != exitOK {
				t.Fatalf("unreadable subdir exit=%d stderr=%q", code, errBuf.String())
			}
			if strings.Contains(errBuf.String(), "\x1b") || !strings.Contains(errBuf.String(), `locked\\\u{1B}[31m: open: permission denied`) {
				t.Fatalf("unreadable subdir stderr=%q, want escaped warning", errBuf.String())
			}
		}
	}
}
