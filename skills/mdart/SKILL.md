---
name: mdart
description: Use this skill when the user wants to publish a markdown artifact to the web at an unguessable link, or to manage documents already published there. Triggers on "publish this", "share this as a link", "make a link for this doc", "publish the lesson plan / podcast prep / design doc", "list published docs", "delete that doc", "password-protect this", "rotate the link", "clean up old published docs". Drives the `mdart` CLI against a self-hosted mdart server. Do NOT use for authoring the markdown itself — only for publishing/managing it.
---

# Publish markdown with mdart

mdart is a minimal self-hosted service that turns a markdown file into a
rendered web page at an **unguessable** `/p/<id>` URL (with raw markdown at
`/p/<id>/raw`). Default access is **anyone with the link**; an optional
**per-document password** gates it. This skill owns the workflow — the `mdart`
CLI does the work. Run `mdart <cmd> -h` whenever a flag is unclear.

## Prereqs (check once per session)

- `mdart` is on PATH (e.g. `~/.local/bin/mdart`). If missing, build it from the
  mdart repo: `go build -o ~/.local/bin/mdart ./cmd/mdart`.
- Credentials live in `~/.config/mdart/env` (`0600`, never committed):
  ```sh
  MDART_URL=https://md.example.com
  MDART_TOKEN=<bearer token>
  ```
- The CLI **auto-loads `~/.config/mdart/env`** when `MDART_URL`/`MDART_TOKEN`
  are not already set in the environment — no manual sourcing needed.
  If the file and env vars are both missing, stop and tell the user the server
  isn't wired up yet; do not guess a URL or token.

## Core commands

| Task | Command |
|---|---|
| Publish a file | `mdart publish [--title T] [--ttl 30d] <file.md>` |
| Publish + password | `printf '%s\n' '<pw>' \| mdart publish --password-stdin <file.md>` |
| List everything | `mdart list` |
| Inspect one | `mdart get [--content] <id\|url>` |
| Replace content / rename | `mdart update [--title T] [--ttl 30d] <id\|url> [file.md]` |
| Add / remove password | `printf '%s\n' '<pw>' \| mdart password --stdin <id\|url>` / `mdart password --clear <id\|url>` |
| New unguessable link | `mdart rotate <id\|url>` |
| Delete one | `mdart delete <id\|url>` |
| Delete expired / old | `mdart cleanup --expired` / `mdart cleanup --older-than-days 30` |

**Flags go before positional args** (Go `flag` rule):
`mdart update --title X <id> file.md`, never `mdart update <id> --title X`.

Commands that take `<id|url>` accept either the bare id or the full `/p/<id>`
URL. `publish` and `update` also accept `-` to read markdown from stdin (when
not using `--password-stdin`).

## Workflow

1. **The markdown file is the source of truth.** Publish the file the user
   points at (or just wrote). Don't paste markdown into the API by hand —
   `publish`/`update` read a file path.
2. **Default is public + unguessable.** Publish without a password unless the
   user explicitly asks for one. The 128-bit random id is the access control by
   default (Notesnook-style).
3. **Report the URL.** `publish` and `rotate` print the URL on the first line —
   give that to the user verbatim, plus whether it's password-protected. Raw
   markdown is available at `<url>/raw`.
4. **Track the id.** The `/p/<id>` id is the handle for later manage/delete.
   If the user will iterate on the doc, remember the id (or re-`list` and match
   by title) so `update`/`rotate`/`delete` target the right document.
5. **Manage on request.** "change the password" → `password --stdin` / `--clear`
   (changing the password immediately invalidates existing unlock cookies);
   "this link leaked" → `rotate`; "clean up old ones" → `cleanup
   --older-than-days N` (confirm N with the user before deleting); "remove
   this" → `delete <id>` (confirm the id/title first).

## Conventions

- Title defaults to the first `# H1` heading in the markdown (falling back to
  the file name); pass `--title` only when the user wants a different display
  title.
- Prefer `--password-stdin` / `password --stdin` over `--password` / `--set`
  when setting passwords so they don't appear in process arguments or shell
  history.
- TTL is optional. Use `--ttl` only when the user wants the doc to expire
  (e.g. a time-sensitive prep sheet); otherwise it lives until deleted.
- Keep published artifacts out of tracked repos if they contain anything
  sensitive — publishing does not redact.
- One document per logical artifact. Don't bundle unrelated notes into one doc.

## Anti-patterns

- ❌ Publishing credentials, tokens, `.env` contents, or anything secret — the
  server stores content in the clear (no E2EE); the password gate hides it from
  casual readers, not from the host.
- ❌ Adding a password by default. Link-public is the intended default; only
  gate when asked.
- ❌ Putting the management token in a URL or query string — it goes in the
  `Authorization: Bearer` header via `MDART_TOKEN`.
- ❌ Running `cleanup --older-than-days` without confirming the window — it
  deletes irreversibly.
- ❌ Editing a published doc by re-`publish`ing (creates a duplicate). Use
  `update <id> <file>` to replace in place; the id/URL stays stable.
- ❌ Guessing a server URL or token. If the creds file is absent, say so.

## Self-check before finishing

- [ ] Published the right file; reported the printed URL to the user.
- [ ] Password applied only if the user asked; otherwise left public.
- [ ] For manage/delete/rotate/cleanup, confirmed the target id (and window for
      cleanup) before the destructive call.
- [ ] No secrets were published.
