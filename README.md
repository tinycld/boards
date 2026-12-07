# boards

Kanban boards for tracking work across lists.

A feature package for the [tinycld](https://tinycld.org/) ecosystem. It lives in
its own git repo and is developed as a **workspace member** alongside the
`tinycld` repo — the app shell, with `@tinycld/core` nested at `tinycld/core/`
— and the other feature packages.

Four views over a board — Board, List, Timeline and (with sprints on)
Backlog. Cards carry a key, description, checklist, threaded comments with
reactions, attachments, labels, assignees, a reporter, priority, estimate,
start and due dates, sub-tasks, links to other cards, an epic and a sprint.
Card types (a forms host) add custom fields per type. Around them: @mentions
in comments and descriptions, live presence and collaborative description
editing over a realtime board room, filtering and sorting, multi-select bulk
actions, card activity history, watching and notifications, per-column WIP
limits and card aging, archive and restore, cross-board moves, CSV/JSON export
and a Trello importer, board sharing with people or with groups, share links
for people outside the board (embeddable in another website as a read-only
iframe, with metered attachment downloads), emoji reactions on the card itself
as well as on its comments, GitHub pull requests linked to cards (by hand, or
from a card key found in the branch name, then the PR title, then the PR body;
`server/github_links.go` records only the first source that names a card, and
`skip KEY-1` / `ignore KEY-1` in the body opts a card out, see
`scanSkipDirectives`), burndown / progress / velocity charts, card due dates
and sprint dates on the calendar, keyboard control of the board at `list`
scope (focus, move, archive and compose; `hooks/useBoardShortcuts.ts`), and a
source for core's federated search palette.

**This file is contributor-facing** — how the package plugs into the shell.
User-facing documentation is the in-app help in `help/`, one topic per feature;
prefer adding to that over describing behaviour here twice.

## Automation rules

The package publishes its triggers and actions to the automation-rules engine,
so a rule can fire on board activity. The catalog in
`tinycld/boards/automation.ts` is the source of truth for the list. Each entry
below gives the trigger's condition fields; `project` is labelled "Board" in
every trigger.

- **`boards:card-created`** — "A card is created". A `boards_cards` create.
  Fields: `title`, `description`, `list`, `project`, `due`, `start`,
  `assignees`, `labels`, `priority`, `estimate`.
- **`boards:card-moved`** — "A card moves to another list". An update watching
  `list` only (not `position`), so drag-reordering within a column does not
  fire it. Fields: `title`, `list`, `project`, `due`, `start`, `assignees`,
  `priority`, `estimate`.
- **`boards:card-completed`** — "A card is completed". An update watching
  `list`, gated in Go to lists whose `category` is `done`. It is a separate
  trigger rather than a condition on "moved" because a list's status is a
  property of the list, not the card, and conditions can only read the
  trigger record's own fields. Fields: `title`, `list`, `project`,
  `assignees`.
- **`boards:card-canceled`** — "A card is canceled". The same event, gated to
  lists whose `category` is `canceled`. Same fields as `card-completed`.
- **`boards:card-assigned`** — "A card is assigned". An update watching
  `assignees`. Fields: `title`, `assignees`, `list`, `project`, `due`,
  `start`, `priority`, `estimate`.
- **`boards:card-priority-changed`** — "A card's priority changes". An update
  watching `priority`. Fields: `title`, `priority`, `list`, `project`,
  `assignees`.
- **`boards:card-estimate-changed`** — "A card's estimate changes". An update
  watching `estimate`. Fields: `title`, `estimate`, `priority`, `list`,
  `project`, `assignees`.
- **`boards:card-rescheduled`** — "A card's dates change". An update watching
  `due`, `due_has_time` and `start`. Fields: `title`, `due`, `start`,
  `priority`, `list`, `project`, `assignees`.
- **`boards:card-archived`** — "A card is archived". An update watching
  `archived`, gated in Go to the archive (never the restore). The auto-archive
  sweep's saves fire it too. Fields: `title`, `list`, `project`, `assignees`,
  `priority`.
- **`boards:card-parented`** — "A card's parent changes". An update watching
  `parent`, firing in both directions — a card becoming a sub-task and one
  leaving its family — since "it left my epic" is as worth a rule as the
  reverse. A condition on `parent` separates them. Fields: `title`, `parent`,
  `list`, `project`, `assignees`.
- **`boards:comment-reacted`** — "Someone reacts to a comment". A
  `boards_comment_reactions` create. Fields: `emoji`, `user`, `card`,
  `comment`, `project`.
- **`boards:card-overdue`** / **`boards:card-due-soon`** — "A card becomes
  overdue" / "…is due soon". RECORD triggers watching the two notice stamps the
  due sweep already writes, not anything scheduled, so "once per deadline" is
  inherited from the stamp columns. Both stamps move in BOTH directions (a
  reschedule clears them), so each carries a filter asserting the stamp was
  just SET. Both refuse a card in a `done` or `canceled` list
  (`cardInClosedList`), and `card-due-soon` also refuses an already-overdue
  card. Fields: `title`, `due`, `start`, `priority`, `estimate`, `list`,
  `project`, `assignees`.
- **`boards:card-sprint-changed`** — "A card's sprint changes". An update
  watching `sprint`, firing in both directions like `card-parented`. Fields:
  `title`, `sprint`, `list`, `project`, `assignees`, `priority`, `estimate`.
- **`boards:sprint-started`** / **`boards:sprint-completed`** — sprint
  lifecycle, declared against `boards_sprints` and gated by
  `sprintBecameActive` / `sprintBecameCompleted` so a plain edit to a running
  sprint does not fire them. Fields are the sprint's: `name`, `goal`, `start`,
  `end`, `project`.
- **`boards:pr-opened`** / **`boards:pr-merged`** /
  **`boards:pr-review-requested`** / **`boards:pr-approved`** — the GitHub
  triggers. All four watch DERIVED columns on `boards_cards` (`pr_state`,
  `pr_review_state`) that `server/pr_rollup.go` owns, not the
  `boards_pr_links` rows themselves: a card with three linked PRs would
  otherwise fire three times for one event, and "all linked pull requests
  merge" cannot be expressed by watching a single row at all — the rollup is
  where "no link remains open" is decided. Fields: `title`, `list`, `project`,
  `assignees`; `pr-opened` and `pr-merged` add `priority` and `estimate`.

There is deliberately NO trigger or action for `boards_card_links`. A link row
carries no `project`, and `cardOwnerResolver` — which every boards trigger
shares — resolves a rule's owner through exactly that field. A link trigger
would need a resolver that unions two boards' members and then decides whose
rule may fire on a dependency that spans them, which is a policy question
rather than a wiring one. Filed rather than guessed at.

The actions:
- **`boards:move-card`** — "Move the card to a list". A `kind: 'record-op'`
  action: an update targeting the trigger record, with a `list` param.
- **`boards:set-parent`** — "Make the card a sub-task". A `kind: 'record-op'`
  action with a `parent` param. Its authorizer refuses a parent on another
  board (the same-board invariant the rules pin) and one that is itself a
  sub-task — the engine saves as a superuser, so the rules do not run.
- **`boards:add-assignee`** — "Assign the card to someone". A `kind: 'native'`
  action with a `user` relation param.
- **`boards:add-label`** — "Add a label to the card". A `kind: 'native'` action
  with a `label` relation param targeting the board's own `boards_labels`.
- **`boards:set-priority`** — "Set the card priority". A `kind: 'record-op'`
  update of the trigger record's `priority` select; `none` is one of the
  options so a rule can lower a card as well as raise it.
- **`boards:set-estimate`** — "Set the card estimate". A `kind: 'record-op'`
  update of the trigger record's `estimate` number; `0` clears it.
- **`boards:set-sprint`** / **`boards:remove-from-sprint`** — file a card into
  a named sprint, or clear it. The authorizer refuses a sprint on another board
  and one already completed.
- **`boards:add-to-active-sprint`** — `kind: 'native'`, because "the active
  sprint" is a run-time lookup rather than a value a rule can name when it is
  written. No-ops when the board has no active sprint.
- **`boards:create-card`** — "Create a card". `kind: 'native'`, with params
  `title`, `description` (markdown) and `list`. `title` and `description` are
  templatable; the server clips each to its column's limit (`title` to 500
  runes, `cardTitleRuneLimit`) so a long template expansion cannot fail the
  save. It derives `project` from the destination list (a record-op cannot,
  and a mismatch makes the card invisible) and leaves `number` to the
  OnRecordCreate hook that owns it. Its destination MAY cross boards, gated on
  write access there.
- **`boards:set-due-date`** — "Move the due date". `kind: 'native'`, with one
  `days` param: a whole number of days from the current due date, or from
  today when the card has none, within ±3650 (`maxDueShiftDays`). It is
  relative-only and always lands on a whole day, so it sets `due_has_time` to
  false: the server has no user time zone, so an absolute hour would mean the
  server's. Clears both due-notice stamps so a rule-moved deadline notifies
  again.

Five actions are native: `add-to-active-sprint`, `create-card` and
`set-due-date` for the reasons above, and `add-assignee` and `add-label`
because `assignees` and `labels` are multi-value relations, and a record-op
`set` **replaces** the whole value — appending one entry would silently drop
the rest. Being native is also why every native relation param (`add-assignee`'s
`user`, `add-label`'s `label`, `create-card`'s `list`) declares `relationTarget`
explicitly: a native action names no collection, so its params have no column
to inherit a target from.

Every trigger covers all the cards on a board you belong to, not only cards you
created. `server/automation.go` supplies the server-side pieces:

- `cardOwnerResolver` scopes personal rules by board membership across all of
  them.
- Eleven trigger filters: `sprintBecameActive`, `sprintBecameCompleted`,
  `cardMovedToDoneList`, `cardMovedToCanceledList`, `cardIsArchived`,
  `cardBecameOverdue`, `cardBecameDueSoon`, `cardPROpened`, `cardPRMerged`,
  `cardPRReviewRequested` and `cardPRApproved`.
- A RelationAuthorizer for every relation param (six in all):
  `moveDestinationAuthorizer` (`move-card`'s list, same board),
  `parentAuthorizer`, `sprintAuthorizer`, `assigneeAuthorizer` (board
  membership), `labelAuthorizer` (the label belongs to the same board) and
  `createCardListAuthorizer` (write access on the destination's board).
- The native handlers: `addToActiveSprint`, `addAssignee`, `addLabel`,
  `createCard` and `setDueDate`.

`add-assignee` and `add-label` append through a shared `appendRelation` helper
that routes its write through `MarkEngineWrite`, since `boards_cards` is the very
collection the card triggers watch. It also no-ops when the value is already
present, because an unchanged `Save` still fires the update triggers and burns
a chain-depth level.

Rules are declared with `automation: { definitions: 'automation' }` in
`manifest.ts` plus a `"./automation"` entry in the `package.json` exports map;
the catalog itself lives in `tinycld/boards/automation.ts`. In-app help is
`help/rules.md`. See [Automation
rules](https://tinycld.org/docs/automation-rules) and [the automation
anatomy reference](https://tinycld.org/docs/anatomy/automation).

## Command line

The package contributes its own command group to the `tinycld` binary. The Go
source lives in `cli/` and is declared by a `cli` block in `manifest.ts` naming
the Go module. The OAuth scopes the binary asks for (`boards:read`,
`boards:write`) are not on the manifest: the Go server registers them, and
which collections and routes each one admits, through `oauth.RegisterPackage`:
`server/oauth_scopes.go` builds the `oauth.Package` and `server/register.go`
registers it. The server cross-compiles the binary; users
download it from **Settings → About** ("Command line tools").

Board-level verbs sit directly on the group; everything else is nested under
`column`, `card`, `sprint` and `github`. Cobra is the source of truth for the
list and for `--help`, so this describes the shape rather than counting
commands:

```sh
tinycld boards      list view archive remove export import
tinycld boards column   show add rename move category done wip remove
tinycld boards card     view add edit move copy archive remove \
                        link unlink link-pr unlink-pr react unreact
tinycld boards sprint   list view create edit start complete delete
tinycld boards github   list
```

`column category <list> <backlog|todo|in_progress|done|canceled>` sets a
column's status; `column done` is the older shorthand for the `done` case and
is kept as one. `column wip <list> <limit>` sets a WIP limit, `0` to clear.
`card link` takes `--blocks` / `--related` / `--duplicates`, and `card unlink`
is direction-agnostic. `card link-pr` / `unlink-pr` take a GitHub pull request
URL. `card react` / `unreact` take `<comment-id> <emoji>`: they react to a
COMMENT, and the CLI has no command for reactions on the card itself.
`sprint complete` takes `--unfinished next|new|backlog`. `github list` shows
the repositories a board watches; there is deliberately no `github attach` —
see the file header in `cli/github.go`.

Some CLI commands go through the bespoke routes below, and
`server/oauth_scopes.go` classifies those routes so they work over the OAuth token the CLI holds:
`boards export` (`GET /api/boards/export`, `boards:read`), `boards import`
(`POST /api/boards/import`, `boards:write`), and `card move --board` to
another board and `sprint start` / `complete` (the `EndpointPrefixes` grants
`POST /api/boards/cards/` and `POST /api/boards/sprints/`, `boards:write`).

A board resolves by id, key, or name; a sprint resolves by its number within
the board, by `active` or `next`, or by id — never by name.

Board sharing, membership and repository attachment are deliberately not
exposed on the CLI — manage them in the app. That is a grant boundary, not a
preference: `boards_project_members`, `boards_share_links` and
`boards_project_repos` are registered READ-ONLY for OAuth callers in
`server/oauth_scopes.go`, so a `boards share` or `github attach` would need
that widened first.

In-app help is `help/command-line.md`. See [the command line
tool](https://tinycld.org/docs/command-line-tool) and the [CLI
reference](https://tinycld.org/docs/reference/cli-reference).

## Collections

All registered in `tinycld/boards/collections.ts` (the source of truth for the
list) and created by the migrations in `pb-migrations/`. `project` is
DENORMALIZED onto every content collection (except `boards_card_links`, whose
rules read the project through the linked cards) so a PB rule can resolve board
membership in one hop instead of a back-relation chain:

| Collection | Holds |
|---|---|
| `boards_projects` | a board — name, colour, visibility, per-board sprint and aging settings |
| `boards_project_members` | membership and role (owner / editor / commentor / viewer) |
| `boards_lists` | columns — position, status `category`, `wip_limit` |
| `boards_cards` | the card — plus `parent`, `epic`, `sprint`, denormalized counters |
| `boards_labels` | board-scoped labels, UNIQUE on (project, name) |
| `boards_checklist_items` | checklist rows |
| `boards_comments` | threaded one level |
| `boards_comment_reactions` | (comment, user, emoji) on a comment |
| `boards_card_reactions` | (card, user, emoji) on the card itself — a separate count from its comments' |
| `boards_card_links` | blocks / related / duplicates, stored once, read both ends |
| `boards_card_watchers` | who is notified about a card |
| `boards_attachments` | a PB `file` field, not a `drive_items` row |
| `boards_activity` | the card history feed |
| `boards_epics` | epics, with a server-owned card rollup |
| `boards_sprints` | numbered per board, `planned → active → completed` |
| `boards_sprint_snapshots` | one row per sprint per day; server-only writer |
| `boards_share_links` | tokenized public access, the embed allow-list, and per-link attachment download counters |
| `boards_project_repos` | the GitHub repositories a board watches; READ-ONLY over OAuth |
| `boards_pr_links` | a pull request linked to a card, by webhook or by hand; rolled up onto `boards_cards.pr_state` / `pr_review_state` |

Ordering is by a fractional rank in `position`. **Ranks are NOT unique** — two
offline clients can split the same gap — so every query ordering by rank must
sort `position, id`.

## HTTP endpoints

Most reads and writes go through PocketBase's generated REST API, governed by
the collection rules. These are bespoke, because each does something a record
write cannot:

```
POST   /api/boards/cards/{id}/move          cross-board move: remaps labels by
                                            name, drops non-member assignees,
                                            re-keys, carries children
GET    /api/boards/export?project=&format=  csv | json
POST   /api/boards/import                   Trello or own export; new board only
POST   /api/boards/sprints/{id}/start       stamps commitment
POST   /api/boards/sprints/{id}/complete    stamps outcome, rolls unfinished
GET    /api/boards/share-links              list
POST   /api/boards/share-link               mint
PATCH  /api/boards/share-link/{id}          edit embed policy (domains, live)
DELETE /api/boards/share-link/{id}          revoke
GET    /api/boards/share-link/{token}       metadata (role, board, sign-in needed)
POST   /api/boards/share-link/{token}/otp-request
POST   /api/boards/share-link/{token}/otp-verify
```

Three more surfaces are registered through core rather than mounted here.
Realtime: `server/realtime.go`'s `registerRealtime` wires
`/api/realtime/boards/<projectID>` (one room per board) through
`realtime.RegisterRoomKindWith`; its `makeAuthorize` admits only a
non-disabled member of that board. Search: `server/register.go` calls `fts.RegisterSync` with `ftsConfigFor(app)` —
index-sync hooks only, deliberately not `fts.Register`, so there is no
`GET /api/boards/search`; boards has no in-app search box, and the federated
`/api/search` behind the app's search palette (`/`, with a `boards:` chip) is
the index's only reader. `server/search.go` defines the `search.Source` that
feeds it, registered from `server/register.go` via `search.RegisterSources`;
`tinycld/boards/search-adapter.ts` supplies the client-side selection handler.
GitHub: `POST /api/webhooks/github` is core's
`webhookin` route; `server/github_webhook.go` registers the `github` source
that receives pull-request deliveries and writes `boards_pr_links`.

A bespoke route runs no rule engine, so each restates its own authorization.
Every route except the three public share-link routes binds
`requireEnabledAuth`, which refuses an anonymous caller (401) and a disabled
account (403): a token minted before the account was disabled stays valid
until it expires, and no collection rule runs here to catch it.

## Development

The package is one member of a tinycld workspace. To work on it you need a
workspace root containing at least the `tinycld` member (the app shell, with
`@tinycld/core` nested inside it) and this package as siblings, linked by a
single `pnpm install` at the root.

```sh
# In a fresh workspace directory, clone this package into a member slot…
git clone git@github.com:tinycld/boards.git

# …then assemble the rest of the workspace (the tinycld member + the workspace
# package.json / tinycld.packages.ts). bootstrap --assemble-only skips
# dirs that already exist.
npx @tinycld/bootstrap@latest --assemble-only

# Link every member with one install at the WORKSPACE ROOT (never inside a
# member — siblings have no node_modules of their own; deps hoist to the root).
pnpm install

# Run the full stack (Expo + PocketBase, single-port dev proxy) from the shell.
cd tinycld
pnpm run dev
```

## Checks

All checks run **scoped to this member** through `tinycld-pkg`, which reuses the
app shell's biome config, tsconfig base, and vitest/playwright configs (so
`@tinycld/core/*`, uniwind augments, and PocketBase types all resolve):

```sh
cd boards
pnpm exec tinycld-pkg check       # biome + typecheck + vitest
pnpm exec tinycld-pkg typecheck   # tsc only
pnpm exec tinycld-pkg test        # vitest unit tests
pnpm exec tinycld-pkg test:e2e    # playwright e2e specs (full preset only — packages with screens)
```

`tinycld-pkg` runs no Go. The Go tests (the RLS suites and the server logic)
and the CLI's tests run with `go test`, each in its own module:

```sh
cd boards/server && go test ./...
cd boards/cli && go test ./...
```

This repo ships no `biome.json` — it inherits the ecosystem-wide rules through
the workspace-root config (a generated copy of the app shell's canonical `biome.json`),
so `biome check .` from inside this member, single-file checks, and the editor's
biome LSP all resolve the right rules. Add a `biome.json` here only if this
package genuinely needs to override a rule:

```jsonc
{
    "$schema": "https://biomejs.dev/schemas/2.5.1/schema.json",
    "root": false,
    "extends": "//",
    "linter": { "rules": { /* your overrides */ } }
}
```

## CI

`.github/workflows/ci.yml` runs typecheck, unit tests, Go tests, and e2e on
every push to `main` and every PR. It checks out this PR's code into a member
slot, assembles the rest of the workspace (the `tinycld` member + the workspace
`package.json` and coordination files) via `npx @tinycld/bootstrap
--assemble-only`, installs at the workspace root, and runs `tinycld-pkg check`,
`go build ./...` and `go test -timeout 25m ./...` in `server/`, `gofmt -l`,
`go vet ./...` and `go test ./...` in `cli/`, and `tinycld-pkg test:e2e`.

## Package anatomy

- `manifest.ts` — the single source of truth for this package's capabilities:
  `routes` + `publicRoutes`, `nav`, `sidebar`, `accountSettings` (the per-user
  GitHub panel), `help`, `tests`, `search`, two calendar `eventSources`
  (`boards-due`, `boards-sprints`), `quota` (attachments count against the
  storage ceiling by their `size` column), `migrations`, `server`, `cli`,
  `collections`, `automation`, `notifications` (the notify event catalog in
  `notify-events.ts`), `notificationTypes` (the server notification types,
  each with a switch under Settings → Notifications), `forms` (cards are a forms host: `forms/hosts.ts`,
  `forms/ui.ts`), `seed`, `repository`, `peerVersions`
- `package.json` — name, exports map, `tinycld-pkg` scripts, peer deps
- `tsconfig.json` — extends the app shell's package tsconfig base
- `vitest.config.ts` (and `playwright.config.ts` — full preset only) — thin configs spreading the app's
- `pb-migrations/` — the schema; a shipped migration is FROZEN, changes append
- `server/` — the Go module (`tinycld.org/packages/boards`): the bespoke
  endpoints above, the hooks that own server-side columns (card numbers,
  counters, `list_changed_at`, epic and sprint rollups), the sweeps
  (due notices, auto-archive, sprint automation), and the RLS test suites that
  drive the real REST router as several users
- `server/realtime.go`, `server/onconnect.go`, `server/board_doc_state.go`,
  `server/flush.go` — the realtime board room (one per board): presence,
  role-gated document writes, and the flush of collaborative descriptions and
  custom fields back to the cards
- `server/offboard.go` — a leaver's boards data: authorship reassigns, a board
  the leaver alone owns gets a new owner, and a direct `users` delete cannot
  strip a shared board of its only owner
- `server/share_download_meter.go`, `server/share_link_counters.go` — meter
  attachment downloads on a shared board against the link's ceilings
- `server/import_quiet.go` — silences the per-card activity and notification
  hooks during a bulk import
- `server/register.go` also registers `boards_project_members` as a group grant
  table, so sharing a board with a group gives each member a derived row
- `server/automation.go` — the owner resolver, trigger filters, relation
  authorizers and native action handlers for the automation catalog
- `server/oauth_scopes.go` — the `boards:read` / `boards:write` scopes and the
  collections and routes each admits to an OAuth caller
- `server/search.go` — the federated-search source (the `ftsConfigFor(app)` config it queries
  lives in `server/register.go`)
- `server/github_*.go`, `server/pr_rollup.go` — the GitHub App credential,
  webhook deliveries, link discovery, and the per-card PR state rollup
- `server/embed.go` — tells core which origins may frame `/p/boards/<token>`
- `help/` — in-app help topics, one file per topic, surfaced at `/help`
- `docs/` — contributor plans and the TODO list (`PLAN-debts.md`,
  `PLAN-tier2-open.md`, `TODO.md`)
- `cli/` — Go source for this package's `tinycld` command group
- `tinycld/boards/` — the TypeScript surface: `screens/` (`index.tsx`
  redirects to the last or first board and shows the no-boards prompt only
  when there is none; a press before the redirect lands cancels it, and the
  route then shows a board picker (`components/BoardPicker.tsx`); then a board, a card, and My cards, under a `_layout`
  that also keeps the board list in step with membership grants and
  revocations),
  `public-screens/[token].tsx` (the share-link page at `/p/boards/<token>`,
  outside the app shell), `settings/github.tsx` (Settings → Account → GitHub),
  `sidebar.tsx`, `search-adapter.ts`, `notify-events.ts`, `forms/` (the card
  form host, its fields and sections),
  `calendar-source.ts` + `calendar-sprint-source.ts`, `collections.ts`,
  `types.ts`, `seed.ts` (the manifest's `seed`), hooks, `lib/` (rank arithmetic, board projection, filtering,
  selection), `stores/`, and components grouped by area (`detail/`, `table/`,
  `timeline/`, `backlog/`, `filter/`, `sharing/`)
- `tinycld/boards/automation.ts` — the automation trigger + action catalog
- `tests/` — vitest unit tests (and Playwright e2e specs — full preset only)
