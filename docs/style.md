# Documentation style

Guidelines for pages in `docs/`, `README.md`, and Go doc comments.

## Principles

- **Be concrete and concise.** State the normal behavior directly, show a real example, and avoid filler words ("simply", "just", "note that", "please").
- **Address the reader directly.** Use "you" and active verbs ("Pathshape skips symbolic links", not "symbolic links are not followed").
- **Keep paragraphs short.** Aim for 1–3 sentences per paragraph. Use tables or bullet lists for three or more parallel items.
- **State guarantees honestly.** Never overpromise: discovery is sampled, recount is exact, and known limits belong in [architecture.md](architecture.md#known-limits).
- **Write American English everywhere.** Use American spellings ("color", "behavior", "labeled", "summarize", "canonicalize") in documentation, Go comments, identifiers, and error messages.

## Automated checks

`go test ./docs` runs two checks automatically in CI:

1. **Link and anchor verification (`TestMarkdownLinks`):** Every relative link in `*.md` and `docs/*.md` must point to an existing file, and every `#anchor` must match a heading in the target document.
2. **American English spelling (`TestAmericanSpelling`):** Scans `.md`, `.go`, `.yml`, and `.yaml` files in the repository and fails on British spellings.
