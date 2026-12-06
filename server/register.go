package boards

import (
	"context"
	"time"

	"ganigeorgiev.com/pocketbase/pocketbase"
	"ganigeorgiev.com/pocketbase/pocketbase/core"

	"tinycld.org/core/background"
	"tinycld.org/core/forms"
	"tinycld.org/core/fts"
	"tinycld.org/core/groups"
	"tinycld.org/core/oauth"
	"tinycld.org/core/search"
	"tinycld.org/core/sharequota"
)

// ftsConfigFor is the cards FTS index/search config, driving the index-sync
// hooks (fts.RegisterSync) and the federated search source in search.go;
// boards mounts no search route of its own. The fts_boards virtual table is
// created by pb-migrations/2090000101; this only reads and writes it.
//
// description is markdown source rather than HTML, so it is indexed verbatim.
// fields is computed: what a card's custom values mean depends on its type,
// another row, which is why the config needs the app.
func ftsConfigFor(app core.App) fts.Config {
	return fts.Config{
		Slug:       "boards",
		Collection: "boards_cards",
		Table:      "fts_boards",
		Columns: []fts.Column{
			{FTS: "title", Field: "title"},
			{FTS: "description", Field: "description"},
			{FTS: "fields", Text: customFieldsText(app)},
		},
		Scope: fts.MemberScope{
			Table:       "boards_project_members",
			MemberField: "project",
			UserField:   "user",
			RecordField: "project",
		},
		Output: []fts.OutputColumn{
			{Name: "title"},
			{Name: "project"},
			{Name: "list"},
			// The card key's numeric half, so a palette row can show OTTER-123.
			//
			// Deliberately an OUTPUT column and NOT an indexed one. FTS5 cannot
			// ALTER-add a column, so indexing the key would mean dropping,
			// recreating and backfilling fts_boards — real risk to the only search
			// index boards has — and it would not even work well: `porter
			// unicode61` splits OTTER-123 on the hyphen, so the full key would
			// match every card on the OTTER board plus everything mentioning
			// "123". Exact-key lookup belongs to the URL resolver
			// (hooks/useBoardRoute.ts, with lib/card-key.ts and
			// lib/board-route.ts), which is the right shape for it.
			{Name: "number", Type: "number"},
		},
		// Someone typing `/` wants active work, not history.
		ExcludeField: "archived",
	}
}

// shareVisitorFormsClause vouches, to core's forms read rules, for an
// anonymous share-link visitor: a form is readable when a card of a shared
// board uses it. A shared board's card renders through its type, so the
// visitor needs that type's labels and rules, and no other form.
//
// It is written from the forms record's side, and each link term walks the
// same path to one share link, so PocketBase evaluates them on the same joined
// row (an inactive link with the right token beside an active one with another
// token admits no one). The terms:
//   - the header is set. Without it the token term compares a link's token
//     with NULL, which PocketBase rewrites to also match a missing value, and
//     a form no shared card uses joins only missing link rows. is_active would
//     refuse that row as well, but the clause must not rest on a side effect
//     of another term;
//   - then 1980000003's token check, as the token() helper in
//     pb-migrations/2040000001 writes it. token: the visitor carries this
//     link's token (lib/share-token.ts sends it as X-Share-Token on every
//     request); is_active: the owner has not turned the link off; expires_at:
//     the link has no expiry, or it has not passed.
const shareVisitorFormsClause = `@request.headers.x_share_token != ""` +
	` && boards_cards_via_form.project.boards_share_links_via_project.token ?= @request.headers.x_share_token` +
	` && boards_cards_via_form.project.boards_share_links_via_project.is_active ?= true` +
	` && (boards_cards_via_form.project.boards_share_links_via_project.expires_at ?= "" || boards_cards_via_form.project.boards_share_links_via_project.expires_at ?> @now)`

// registerFormReaders is the one place boards vouches for anonymous form
// readers, so the tests that compose the rules register what Register does.
func registerFormReaders() {
	forms.RegisterPublicReader(shareVisitorFormsClause)
}

// Register wires server-side behavior for the Boards package. Core's generator
// injects a call to this from server/package_extensions.go once the package is
// linked.
//
// Boards is deliberately rule-first: authorization decisions live in the
// access rules the migrations ship (see
// pb-migrations/1980000000_create_boards_collections.js), not in Go hooks,
// because the rules are the ENTIRE authorization for every path that does not
// run through a hook — the REST API a client drives directly, and any future
// caller we do not control. A Go guard can only add to them, never stand in for
// them. The *_rls_test.go files in this directory are what hold that line; they
// bind no hooks and measure the rule engine alone.
//
// NOTE: earlier comments across this package justified the above with "a hosted
// multi-org tenant runs no feature Go at all". That is not true, and anything
// relying on it should be re-read. tinycld/server/main.go hands the SAME
// generated registerPackageExtensions to the tenant path and the single-org
// path ("the SAME generated registrar serves both modes … the artifact is the
// gate"), and multi-org/README.md says a tenant "registers its linked feature Go
// unconditionally". So this file DOES run on a hosted tenant. The rule-first
// design stands on its own merits above; the old rationale was simply wrong.
//
// What lives here is what a rule genuinely cannot express: hooks that own
// server-side columns (card numbers, counters and rollups — a rule cannot
// aggregate), guards that must see more than one row (the last-owner guard,
// sub-task cycles, sprint invariants), the realtime board room and its document
// flush (a WebSocket upgrade never passes through the collection rules), the
// bespoke HTTP routes (cross-board move, sprint start/complete, import/export,
// share-link minting — 32 bytes of entropy must come from the server), the
// automation handlers, the GitHub webhook and PR rollup, the background sweeps,
// and offboarding.
func Register(app *pocketbase.PocketBase) {
	registerShared(app)
	// Boards binds no listener and mounts no protocol server, so this single
	// entry point serves the single-org app and a multi-org tenant
	// identically. If hosted behavior must ever differ, detect it with
	// coreserver.GetEmbeddedContext — never fork registerShared.
}

// registerShared is the single source of truth for what BOTH compositions run.
func registerShared(app *pocketbase.PocketBase) {
	// What an OAuth token may reach in this package. Core knows nothing about
	// it until this runs; see oauth.Package for the shape.
	oauth.RegisterPackage(oauthPackage())

	// Which of our public pages a third-party site may frame. Same inversion
	// as the scopes above: the answer lives on a boards_share_links row that
	// only we can read, so core asks us rather than knowing our routes.
	registerEmbedPolicy(app)

	// Attachment bytes on a shared board are metered against the link that
	// served them. Same inversion again: core owns the ceilings and binds the
	// hook, but only we know that an attachment belongs to a board, that a
	// board can be shared, or which header carries the token.
	if err := sharequota.RegisterMetered(sharequota.MeteredCollection{
		Slug:       "boards",
		Collection: "boards_attachments",
		Meter:      meterAttachmentDownload,
	}); err != nil {
		shareLog.Error("could not register the attachment download meter", "err", err)
	}

	// A share-link visitor reads the types of the shared board's cards. Core's
	// forms rules need a session and cannot name us, so we hand it the clause
	// that vouches for the visitor; it is composed in on serve.
	registerFormReaders()

	// What happens to a departing user's boards data: authorship reassigns,
	// and a board the leaver alone owns gets a new owner. See offboard.go.
	registerOffboard()

	// Core expands a group grant (group set, user empty) on this table into one
	// derived row per member, inside the same transaction. Our rules already
	// test `user`, so a derived row is a member like any other.
	groups.RegisterGrantTable(groups.GrantTable{
		Collection:    "boards_project_members",
		ResourceField: "project",
	})

	// Personal automation rules on cards resolve their owner through board
	// membership; created_by would scope them to whoever made the card, so a
	// colleague moving your card would never fire your rule.
	registerAutomation()

	// The GitHub webhook source. Core owns the transport (signature, replay,
	// rate limit) and names no package; this supplies the interpretation.
	registerGitHubWebhook()

	registerBoardCounters(app)
	// The sub-task rollup is a counter in the sense above — recompute, never
	// delta, never fail the write — but it recounts the card's PARENT rather
	// than the card written, and a re-parent recounts two. See card_parent.go.
	registerCardParentRollup(app)
	// The epic rollup is the same shape one collection over — it recounts the
	// card's EPIC, and a re-file recounts two — but it sums POINTS rather than
	// counting rows, with an unestimated card worth 1. See epic_rollup.go.
	registerEpicRollup(app)
	// The PR rollup, the epic shape again: it derives pr_state from the card's
	// link rows so the card face and the automation triggers read ONE value.
	// All-merged is the semantic — a card moves when its LAST open PR merges.
	registerPRRollup(app)
	// The sprint rollup, the epic shape again but with a count beside the
	// points and no floor. See sprint_rollup.go.
	registerSprintRollup(app)
	// Unrelated to the counters above despite the adjacency, and the opposite
	// of them in every invariant: this one is a monotonic sequence, it runs
	// before the row lands, and it FAILS the write when it cannot allocate.
	// See card_number.go.
	registerCardNumbers(app)
	// Cycle and depth on the sub-task tree — the two things the same-board
	// rule in 1980000015 cannot express, because a rule sees one row and
	// cannot walk a chain. Fails the write, like registerCardNumbers.
	registerCardParentGuard(app)
	registerReactionEmojiGuard(app)
	// Self-links and contradictory blocks-both-ways pairs: what the unique
	// index and the rules cannot say. See card_links.go.
	registerCardLinkGuard(app)
	// The sprint invariants — created planned, forward-only, one active per
	// board, a card joins only an open sprint — then the server-owned
	// columns and the number. Guard first so a refused row never reaches the
	// allocator. See sprint_guard.go, sprint_owned_columns.go, sprint_number.go.
	registerSprintGuard(app)
	registerSprintOwnedColumns(app)
	registerSprintNumbers(app)
	// edited_at on comments is server-owned the same way `number` is: the
	// hook stamps it when the body actually changes and discards any
	// client-supplied value when it does not. See comment_edited.go.
	registerCommentEditedAt(app)
	registerCardArchivedAt(app)
	// list_changed_at is server-owned the same way archived_at is; the
	// auto-archive sweep counts from it. See list_changed_at.go.
	registerListChangedAt(app)
	registerActorCapture(app)
	registerCardActivity(app)
	// Links write history onto BOTH cards, so this is separate from
	// registerCardActivity's card-shaped diffs. See card_links.go.
	registerCardLinkActivity(app)
	registerAutoWatch(app)
	registerCardNotifications(app)
	registerSprintNotifications(app)
	registerDueNotices(app)
	registerMemberLastOwnerGuard(app)
	// A direct users delete must not strip a shared board of its only owner.
	// See offboard.go.
	registerSoleOwnerDeleteGuard(app)
	rt := registerRealtime(app)

	// FTS index-sync record hooks only — deliberately NOT fts.Register, which
	// would also mount GET /api/boards/search. Boards has no in-app search box,
	// so the federated /api/search is its only reader; a per-package route
	// would be dead on arrival.
	fts.RegisterSync(app, ftsConfigFor(app))

	// Boards' contribution to the federated GET /api/search. Registered here
	// rather than in Register so a hosted tenant and a self-hosted deployment
	// search identically.
	search.RegisterSources(searchSource())

	registerShareLinkEndpoints(app, rt)
}

// registerShareLinkEndpoints mounts every boards HTTP route (share links, the
// cross-board card move, sprint start/complete, export and import) and starts
// the background sweeps (due notices, auto-archive, sprints).
//
// There is deliberately no public share-link READ endpoint: a share-link
// visitor reads the board through the ORDINARY collection REST and realtime,
// because pb-migrations/1980000003 lets their token satisfy the list/view
// rules. That is the whole point of the rules-based design — no snapshot
// endpoint to keep in step with the board UI, and no second read path to audit.
//
// Every route requires an enabled account except the three marked PUBLIC in
// bindShareLinkRoutes (link metadata and the OTP exchange). A public route is
// one that omits requireEnabledAuth; there is no exemptPaths list to add to.
func registerShareLinkEndpoints(app *pocketbase.PocketBase, rt *boardRealtime) {
	app.OnServe().BindFunc(func(e *core.ServeEvent) error {
		bindShareLinkRoutes(e)
		bindCardRoutes(e, rt)
		bindSprintRoutes(e)
		bindExportRoutes(e)
		bindImportRoutes(e)
		jobs := background.For(app, "boards")
		// A minute ticker for due-date notices.
		jobs.Run("boards due notice sweep", func(ctx context.Context) {
			sweepEvery(ctx, app, "due notices", dueNoticeInterval, func(now time.Time) { checkDueNotices(app, now) })
		})
		// A quarter-hour ticker archiving cards that have sat finished for
		// longer than their board allows. See auto_archive.go.
		jobs.Run("boards auto-archive sweep", func(ctx context.Context) {
			sweepEvery(ctx, app, "auto-archive", autoArchiveInterval, func(now time.Time) { sweepAutoArchive(app, now) })
		})
		// A quarter-hour ticker for the sprint snapshots and the optional
		// auto-start / auto-complete. See sprint_scheduler.go.
		jobs.Run("boards sprint sweep", func(ctx context.Context) {
			sweepEvery(ctx, app, "sprints", sprintSweepInterval, func(now time.Time) { sweepSprints(app, now) })
		})
		return e.Next()
	})
}

// bindShareLinkRoutes is the route table itself, split out so the tests mount
// the SAME one rather than a paraphrase. A test that registered its own routes
// would keep passing after this table changed.
func bindShareLinkRoutes(e *core.ServeEvent) {
	e.Router.POST("/api/boards/share-link", func(re *core.RequestEvent) error {
		return handleCreateShareLink(e.App, re)
	}).BindFunc(requireEnabledAuth)

	e.Router.GET("/api/boards/share-links", func(re *core.RequestEvent) error {
		return handleListShareLinks(e.App, re)
	}).BindFunc(requireEnabledAuth)

	e.Router.PATCH("/api/boards/share-link/{id}", func(re *core.RequestEvent) error {
		return handleUpdateShareLink(e.App, re)
	}).BindFunc(requireEnabledAuth)

	e.Router.DELETE("/api/boards/share-link/{id}", func(re *core.RequestEvent) error {
		return handleRevokeShareLink(e.App, re)
	}).BindFunc(requireEnabledAuth)

	// PUBLIC — no requireEnabledAuth, deliberately. These are how someone with no
	// account gets one: a commentor/editor link holder proves an email address
	// and is minted a membership. A public route here is simply one that omits
	// the middleware; there is no exemptPaths list to add to.
	e.Router.GET("/api/boards/share-link/{token}", func(re *core.RequestEvent) error {
		return handleShareLinkMetadata(e.App, re)
	})

	e.Router.POST("/api/boards/share-link/{token}/otp-request", func(re *core.RequestEvent) error {
		return handleShareOTPRequest(e.App, re)
	})

	e.Router.POST("/api/boards/share-link/{token}/otp-verify", func(re *core.RequestEvent) error {
		return handleShareOTPVerify(e.App, re)
	})
}
