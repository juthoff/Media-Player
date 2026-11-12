# Documentation

Project documentation that is not attached to a particular directory: the repository map, the
architecture decision records, and the conventions the rest of the documentation follows.

## What's in here

| Path | |
|---|---|
| [`architecture.md`](architecture.md) | The map. What lives where, what generates what, how a change travels from the contract to a running add-on. |
| [`decisions/`](decisions/README.md) | Every architecture decision on the record, plus the rules for writing the next one. |

## The division of labour

Four kinds of documentation, and each one deliberately does not do the others' job:

| | Answers | Lives in |
|---|---|---|
| Project README | **Why** the system is shaped this way, the configuration model, the episode-numbering rules | [`../README.md`](../README.md) |
| Architecture | **Where** things live and how they connect | [`architecture.md`](architecture.md) |
| Decision records | **What was decided**, against which alternatives, at what cost | [`decisions/`](decisions/README.md) |
| Directory READMEs | The **local detail** — how one directory works and why | one per directory |

Non-duplication is the rule, not a preference. A fact restated in two documents is a fact that will
be true in one of them a year from now. Every document here states what it deliberately does not
cover and points at the one that does; keep that up.

## Directory READMEs

Every directory in this repository carries a `README.md`, written in the **same commit that creates
the directory**. Retro-fitting documentation is how directories end up described by whoever
happened to read them last rather than by whoever built them.

Required content, in this order:

```markdown
# <what the directory is>

<1-3 sentences: purpose. What it is for, and what consumes it.>

## What's in here          <- mechanics: a table of the files and subdirectories
## How it works            <- mechanics: the flow, the commands, the tooling
## Design                  <- why it is shaped this way; constraints; ADR links
## Not covered here        <- optional: a pointer to the canonical document
```

The three headings may be renamed to something more natural for the directory, and a thin directory
may merge the two mechanics sections into one. What may not be dropped is the content: **purpose,
mechanics, design**. A README that says only what a directory contains, and not how it works or why
it is arranged that way, has not been written yet.

Directories that are still empty get one anyway. Describe what the path is *for* and say plainly
that nothing is built — the same thing [`architecture.md`](architecture.md) does for its table, and
the reason [`../ios/README.md`](../ios/README.md) is useful despite documenting no code.

### Four exceptions

- **Individual Go packages** use an idiomatic package comment — on the `package` clause, or in a
  `doc.go` for a multi-file package — instead of a README. Go already has a place for this, tooling
  reads it, and a README beside it would be a second copy that drifts. This covers everything under
  `server/internal/` and `server/cmd/`;
  [`../server/internal/README.md`](../server/internal/README.md) documents the set of them and the
  direction they depend in, and the packages document their own contents.
- **Generated trees** — `server/internal/api/gen/` and `packages/api-client/src/generated/` — get
  nothing. They are overwritten in full on every `make generate`, and the packages that own them
  explain them.
- **Build output** — `bin/`, `web/dist/`, `server/internal/webui/dist/` — gets nothing. None of it
  is tracked.
- **A subdirectory already covered by its parent as part of a set.** `.claude/agents/`,
  `.claude/skills/`, `.claude/rules/`, `.claude/jq/`, `.claude/hooks/` (with its `lib/` and
  `test/`) and `.claude/bin/` are documented together in
  [`../.claude/README.md`](../.claude/README.md), because they are one configuration read as one
  thing; splitting them up would fragment it. Likewise `packages/api-client/src/`, which its
  own package README already covers. `.github/` is covered by
  [`../.github/workflows/README.md`](../.github/workflows/README.md) and has no README of its own,
  because GitHub would show a `.github/README.md` on the repository's front page in place of the
  root one. The rule is one README per *unit*, not per
  node. The test is simple: if the README you are about to write would mostly say "see the parent",
  the parent was enough — and if the parent cannot explain the subdirectory without ballooning, it
  was not a set after all.

## House style

Every document here already follows these; a new one that does not will stand out.

- One `#` H1, then `##` sections. `###` only for sub-steps.
- **Tables** for anything shaped path-to-responsibility, decision-to-rationale, or
  generator-to-output. They are read far more often than prose.
- **Fenced ASCII diagrams** for data flow. No mermaid, no images — a diagram that only renders on a
  web host is a diagram that is invisible in a terminal and in a diff.
- Relative links between documents. ADRs cited inline, as
  [`0007`](decisions/0007-openapi-as-the-shared-contract.md).
- Bold lead-ins for rules: `- **Generated trees are never hand-edited.**`
- Wrap around 100 columns. `docs/` and `ios/` wrap at 80 for historical reasons; either is fine,
  consistency within one file is not optional.
- **No emoji. No AI attribution. No decorative ASCII.**
- Prefer stating the constraint that forced a choice over stating the choice. "`-C server` must be
  in first position" is worth writing down; "runs the generator" is not.

## Not covered here

The standard for documenting *code* — doc comments on every declaration, exported and unexported,
and the language-by-language rules for them — is not a documentation convention so much as a
review gate. It lives in [`../.claude/agents/doc-author.md`](../.claude/agents/doc-author.md), and
for the OpenAPI contract it is enforced by a test: `server/contract_test.go` fails when any
operation, schema, property, response, parameter or header is missing prose.
