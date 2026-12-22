# Security policy

pathshape reads untrusted path names, object keys, listing files, and saved
`Rules` JSON. Treat terminal escape injection, path traversal when walking a
local directory, unbounded memory growth on hostile inputs, and integer
overflow in size totals as security-sensitive.

## Reporting a vulnerability

Do not open a public issue for a vulnerability. Report it privately through
GitHub's private vulnerability reporting: on the repository's **Security** tab,
choose **Report a vulnerability**
(<https://github.com/varveio/pathshape/security/advisories/new>). Include:

- the affected commit or version;
- the operating system and Go version;
- a minimal reproduction (a small listing or `Rules` JSON payload);
- the expected and observed behavior.

## Design boundaries

- **Read-only:** pathshape reads path names and sizes (or directory entries
  when given a local folder). It never reads file contents, hashes files, or
  modifies source trees.
- **Untrusted names:** Tables, messages, and suggested commands escape control
  characters and bidirectional formatting characters so hostile filenames
  cannot forge table rows or inject terminal control sequences. `--select` and
  `--outside` do the same when stdout is a terminal, and write names unchanged
  to a file or pipe.
- **Bounded work and memory:** Discovery uses a fixed-size deterministic
  sample (`InferenceSampleK`), bounded repeated-folder work, and bounded
  per-field numeric range bitmaps. `Rules.UnmarshalJSON` validates every
  predicate before recounting.
- **Checked accounting:** Negative sizes below `UnknownLength` and `int64`
  size overflows return an explicit error (`ErrSizeOverflow`) instead of
  silently wrapping.
