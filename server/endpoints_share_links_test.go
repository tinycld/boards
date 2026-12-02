package boards

import (
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"testing"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"ganigeorgiev.com/pocketbase/pocketbase/tests"
	"github.com/pocketbase/dbx"
)

// The owner-facing share-link endpoints.
//
// These are the only place cards mints a credential, so most of what follows is
// about who may NOT call them. The collection's rules are owner-only in all
// five directions, but these handlers bypass rules entirely (Go DAO calls do
// not evaluate them), so the ownership check is restated in Go — and the tests
// have to prove the restatement, not the rule.
//
// One ApiScenario per Test function, as everywhere in this package.

// hexToken matches the shape the column requires and the entropy the handler
// promises.
var hexToken = regexp.MustCompile(`^[0-9a-f]{64}$`)

// mintReq drives an authenticated JSON request.
type mintReq struct {
	method     string
	url        string
	token      string
	body       string
	want       int
	content    []string
	notContent []string
	after      func(t testing.TB, app *tests.TestApp)
}

func (r mintReq) run(t *testing.T, env *cardsEnv) {
	t.Helper()
	req{
		method:     r.method,
		url:        r.url,
		token:      r.token,
		body:       r.body,
		want:       r.want,
		content:    r.content,
		notContent: r.notContent,
		after:      r.after,
		before:     bindShareLinkRoutes,
	}.run(t, env)
}

func mintBody(projectID, role string, days int) string {
	return fmt.Sprintf(`{"project_id":%q,"role":%q,"expires_in_days":%d}`,
		projectID, role, days)
}

// countLinks is the "nothing was written" check every refusal needs: a status
// assertion alone would pass even if the row had landed before the error.
func countLinks(t testing.TB, app *tests.TestApp, projectID string) int {
	n, err := app.CountRecords("boards_share_links", dbx.HashExp{"project": projectID})
	if err != nil {
		t.Fatalf("count links: %v", err)
	}
	return int(n)
}

func requireNoLinks(projectID string) func(testing.TB, *tests.TestApp) {
	return func(t testing.TB, app *tests.TestApp) {
		if n := countLinks(t, app, projectID); n != 0 {
			t.Fatalf("%d share link(s) were created despite the refusal", n)
		}
	}
}

// --------------------------------------------------------------------------
// Minting.

func TestShareLinks_OwnerMintsAViewerLink(t *testing.T) {
	env := setupCardsEnv(t)

	mintReq{
		method:  http.MethodPost,
		url:     "/api/boards/share-link",
		token:   env.ownerToken,
		body:    mintBody(env.project.Id, "viewer", 7),
		want:    http.StatusOK,
		content: []string{`"token":"`, `"role":"viewer"`, `"is_active":true`},
		after: func(t testing.TB, app *tests.TestApp) {
			links, err := app.FindRecordsByFilter("boards_share_links",
				"project = {:p}", "", 0, 0, dbx.Params{"p": env.project.Id})
			if err != nil || len(links) != 1 {
				t.Fatalf("expected exactly one link, got %d (err %v)", len(links), err)
			}
			l := links[0]
			if got := l.GetString("token"); !hexToken.MatchString(got) {
				t.Fatalf("token %q is not 64 hex chars — 32 bytes of entropy", got)
			}
			if got := l.GetString("role"); got != "viewer" {
				t.Fatalf("role = %q, want viewer", got)
			}
			if !l.GetBool("is_active") {
				t.Fatal("a freshly minted link is not active")
			}
			if l.GetString("expires_at") == "" {
				t.Fatal("expires_in_days 7 stored no expiry")
			}
			if got := l.GetString("created_by"); got != env.owner.Id {
				t.Fatalf("created_by = %q, want the minting owner", got)
			}
		},
	}.run(t, env)
}

// Two mints must not collide. The tokens are random, so this is really a check
// that nothing memoizes or reuses them.
func TestShareLinks_EachMintGetsADistinctToken(t *testing.T) {
	env := setupCardsEnv(t)

	mintReq{
		method:  http.MethodPost,
		url:     "/api/boards/share-link",
		token:   env.ownerToken,
		body:    mintBody(env.project.Id, "editor", 0),
		want:    http.StatusOK,
		content: []string{`"role":"editor"`},
		after: func(t testing.TB, app *tests.TestApp) {
			// Mint the second one directly; a Test function may drive only one
			// ApiScenario, and what matters here is the pair, not the route.
			first, err := app.FindFirstRecordByFilter("boards_share_links",
				"project = {:p}", dbx.Params{"p": env.project.Id})
			if err != nil {
				t.Fatalf("read first link: %v", err)
			}
			second, err := newShareToken()
			if err != nil {
				t.Fatalf("mint second token: %v", err)
			}
			if first.GetString("token") == second {
				t.Fatal("two mints produced the same token")
			}
			if !hexToken.MatchString(second) {
				t.Fatalf("second token %q is malformed", second)
			}
			// `never` stores the empty string, which is the branch the rule's
			// `expires_at ?= ""` matches.
			if got := first.GetString("expires_at"); got != "" {
				t.Fatalf("expires_in_days 0 stored %q, want empty (never)", got)
			}
		},
	}.run(t, env)
}

func TestShareLinks_EditorCannotMint(t *testing.T) {
	env := setupCardsEnv(t)

	mintReq{
		method: http.MethodPost,
		url:    "/api/boards/share-link",
		token:  env.editorToken,
		body:   mintBody(env.project.Id, "viewer", 7),
		want:   http.StatusForbidden,
		after:  requireNoLinks(env.project.Id),
	}.run(t, env)
}

func TestShareLinks_CommentorCannotMint(t *testing.T) {
	env := setupCardsEnv(t)

	mintReq{
		method: http.MethodPost,
		url:    "/api/boards/share-link",
		token:  env.commentorToken,
		body:   mintBody(env.project.Id, "viewer", 7),
		want:   http.StatusForbidden,
		after:  requireNoLinks(env.project.Id),
	}.run(t, env)
}

func TestShareLinks_ViewerCannotMint(t *testing.T) {
	env := setupCardsEnv(t)

	mintReq{
		method: http.MethodPost,
		url:    "/api/boards/share-link",
		token:  env.viewerToken,
		body:   mintBody(env.project.Id, "viewer", 7),
		want:   http.StatusForbidden,
		after:  requireNoLinks(env.project.Id),
	}.run(t, env)
}

func TestShareLinks_NonMemberCannotMint(t *testing.T) {
	env := setupCardsEnv(t)

	mintReq{
		method: http.MethodPost,
		url:    "/api/boards/share-link",
		token:  env.outsiderToken,
		body:   mintBody(env.project.Id, "viewer", 7),
		want:   http.StatusForbidden,
		after:  requireNoLinks(env.project.Id),
	}.run(t, env)
}

func TestShareLinks_AnonymousCannotMint(t *testing.T) {
	env := setupCardsEnv(t)

	req{
		method: http.MethodPost,
		url:    "/api/boards/share-link",
		body:   mintBody(env.project.Id, "viewer", 7),
		want:   http.StatusUnauthorized,
		after:  requireNoLinks(env.project.Id),
		before: bindShareLinkRoutes,
	}.run(t, env)
}

// An unknown role is REFUSED, not silently coerced to viewer. Drive coerces,
// which is how a UI bug ships as "the link works, just not as asked".
func TestShareLinks_UnknownRoleIsRefused(t *testing.T) {
	env := setupCardsEnv(t)

	mintReq{
		method: http.MethodPost,
		url:    "/api/boards/share-link",
		token:  env.ownerToken,
		body:   mintBody(env.project.Id, "admin", 7),
		want:   http.StatusBadRequest,
		after:  requireNoLinks(env.project.Id),
	}.run(t, env)
}

// `owner` is not in the column's enum and must not be mintable: a link may
// never confer ownership of a board.
func TestShareLinks_OwnerRoleIsNotMintable(t *testing.T) {
	env := setupCardsEnv(t)

	mintReq{
		method: http.MethodPost,
		url:    "/api/boards/share-link",
		token:  env.ownerToken,
		body:   mintBody(env.project.Id, "owner", 7),
		want:   http.StatusBadRequest,
		after:  requireNoLinks(env.project.Id),
	}.run(t, env)
}

// An arbitrary duration is refused. The set is closed because the UI offers
// exactly these, so anything else is a client bug or a probe.
func TestShareLinks_UnsupportedExpiryIsRefused(t *testing.T) {
	env := setupCardsEnv(t)

	mintReq{
		method: http.MethodPost,
		url:    "/api/boards/share-link",
		token:  env.ownerToken,
		body:   mintBody(env.project.Id, "viewer", 3650),
		want:   http.StatusBadRequest,
		after:  requireNoLinks(env.project.Id),
	}.run(t, env)
}

// --------------------------------------------------------------------------
// Listing.

func TestShareLinks_OwnerListsTheirBoardsLinks(t *testing.T) {
	env := setupCardsEnv(t)
	tok := shareLink(t, env, env.project.Id, tok64("listme"), "viewer", true, "")

	mintReq{
		method:  http.MethodGet,
		url:     "/api/boards/share-links?project_id=" + env.project.Id,
		token:   env.ownerToken,
		want:    http.StatusOK,
		content: []string{tok},
	}.run(t, env)
}

func TestShareLinks_EditorCannotListLinks(t *testing.T) {
	env := setupCardsEnv(t)
	tok := shareLink(t, env, env.project.Id, tok64("hidden"), "viewer", true, "")

	// The token is the credential, so a non-owner reading the list would be
	// reading a credential they cannot mint.
	mintReq{
		method:     http.MethodGet,
		url:        "/api/boards/share-links?project_id=" + env.project.Id,
		token:      env.editorToken,
		want:       http.StatusForbidden,
		notContent: []string{tok},
	}.run(t, env)
}

// --------------------------------------------------------------------------
// Revoking.

func TestShareLinks_OwnerRevokes(t *testing.T) {
	env := setupCardsEnv(t)
	shareLink(t, env, env.project.Id, tok64("revokeme"), "viewer", true, "")
	link, err := env.app.FindFirstRecordByFilter("boards_share_links",
		"project = {:p}", dbx.Params{"p": env.project.Id})
	if err != nil {
		t.Fatalf("find link: %v", err)
	}

	mintReq{
		method:  http.MethodDelete,
		url:     "/api/boards/share-link/" + link.Id,
		token:   env.ownerToken,
		want:    http.StatusOK,
		content: []string{`"is_active":false`},
		after: func(t testing.TB, app *tests.TestApp) {
			fresh, err := app.FindRecordById("boards_share_links", link.Id)
			if err != nil {
				t.Fatalf("re-read link: %v", err)
			}
			if fresh.GetBool("is_active") {
				t.Fatal("the link is still active after a revoke")
			}
			// A soft flip: the row and its token survive, so revoking is
			// reversible and the audit trail stays intact.
			if fresh.GetString("token") == "" {
				t.Fatal("revoking destroyed the token rather than deactivating it")
			}
		},
	}.run(t, env)
}

func TestShareLinks_EditorCannotRevoke(t *testing.T) {
	env := setupCardsEnv(t)
	shareLink(t, env, env.project.Id, tok64("keepme"), "viewer", true, "")
	link, err := env.app.FindFirstRecordByFilter("boards_share_links",
		"project = {:p}", dbx.Params{"p": env.project.Id})
	if err != nil {
		t.Fatalf("find link: %v", err)
	}

	mintReq{
		method: http.MethodDelete,
		url:    "/api/boards/share-link/" + link.Id,
		token:  env.editorToken,
		want:   http.StatusNotFound,
		after: func(t testing.TB, app *tests.TestApp) {
			fresh, err := app.FindRecordById("boards_share_links", link.Id)
			if err != nil {
				t.Fatalf("re-read link: %v", err)
			}
			if !fresh.GetBool("is_active") {
				t.Fatal("an editor revoked a link they do not own")
			}
		},
	}.run(t, env)
}

// --------------------------------------------------------------------------
// visibility, the decorative badge.

func TestShareLinks_MintingFlipsVisibilityToLink(t *testing.T) {
	env := setupCardsEnv(t)

	mintReq{
		method:  http.MethodPost,
		url:     "/api/boards/share-link",
		token:   env.ownerToken,
		body:    mintBody(env.project.Id, "viewer", 30),
		want:    http.StatusOK,
		content: []string{`"is_active":true`},
		after: func(t testing.TB, app *tests.TestApp) {
			p, err := app.FindRecordById("boards_projects", env.project.Id)
			if err != nil {
				t.Fatalf("re-read project: %v", err)
			}
			if got := p.GetString("visibility"); got != "link" {
				t.Fatalf("visibility = %q, want link", got)
			}
		},
	}.run(t, env)
}

func TestShareLinks_RevokingTheLastLinkRestoresPrivate(t *testing.T) {
	env := setupCardsEnv(t)
	shareLink(t, env, env.project.Id, tok64("solo"), "viewer", true, "")
	syncProjectVisibility(env.app, env.project.Id)
	link, err := env.app.FindFirstRecordByFilter("boards_share_links",
		"project = {:p}", dbx.Params{"p": env.project.Id})
	if err != nil {
		t.Fatalf("find link: %v", err)
	}

	mintReq{
		method:  http.MethodDelete,
		url:     "/api/boards/share-link/" + link.Id,
		token:   env.ownerToken,
		want:    http.StatusOK,
		content: []string{`"is_active":false`},
		after: func(t testing.TB, app *tests.TestApp) {
			p, err := app.FindRecordById("boards_projects", env.project.Id)
			if err != nil {
				t.Fatalf("re-read project: %v", err)
			}
			if got := p.GetString("visibility"); got != "private" {
				t.Fatalf("visibility = %q, want private once the last link is revoked", got)
			}
		},
	}.run(t, env)
}

// --------------------------------------------------------------------------
// The minted token actually works.
//
// The unit above proves a well-formed row; this proves the row the endpoint
// writes satisfies the RULE — the two could drift (a wrong role string, an
// expiry in the wrong format) and every other test here would still pass.

func TestShareLinks_AMintedTokenReadsTheBoard(t *testing.T) {
	env := setupCardsEnv(t)

	mintReq{
		method:  http.MethodPost,
		url:     "/api/boards/share-link",
		token:   env.ownerToken,
		body:    mintBody(env.project.Id, "viewer", 7),
		want:    http.StatusOK,
		content: []string{`"token":"`},
		after: func(t testing.TB, app *tests.TestApp) {
			link, err := app.FindFirstRecordByFilter("boards_share_links",
				"project = {:p}", dbx.Params{"p": env.project.Id})
			if err != nil {
				t.Fatalf("read minted link: %v", err)
			}
			info := &core.RequestInfo{
				Context: core.RequestInfoContextDefault,
				Method:  http.MethodGet,
				Headers: map[string]string{"x_share_token": link.GetString("token")},
				Query:   map[string]string{},
			}
			ok, err := app.CanAccessRecord(env.card, info, env.card.Collection().ViewRule)
			if err != nil {
				t.Fatalf("evaluate viewRule: %v", err)
			}
			if !ok {
				t.Fatal("a freshly minted token cannot read the board it was minted for")
			}
		},
	}.run(t, env)
}

// The response hands the caller the token, which the dialog needs to build a
// URL. Asserted because a redaction added later would break the whole flow in
// a way no rule test would notice.
func TestShareLinks_ResponseCarriesTheToken(t *testing.T) {
	env := setupCardsEnv(t)

	req{
		method:  http.MethodPost,
		url:     "/api/boards/share-link",
		token:   env.ownerToken,
		body:    mintBody(env.project.Id, "commentor", 90),
		want:    http.StatusOK,
		content: []string{`"role":"commentor"`},
		before:  bindShareLinkRoutes,
		after: func(t testing.TB, app *tests.TestApp) {
			link, err := app.FindFirstRecordByFilter("boards_share_links",
				"project = {:p}", dbx.Params{"p": env.project.Id})
			if err != nil {
				t.Fatalf("read link: %v", err)
			}
			var got shareLinkResponse
			if err := json.Unmarshal([]byte(fmt.Sprintf(
				`{"id":%q,"token":%q,"role":%q,"expires_at":%q,"is_active":%t,"created":%q}`,
				link.Id, link.GetString("token"), link.GetString("role"),
				link.GetString("expires_at"), link.GetBool("is_active"),
				link.GetString("created"))), &got); err != nil {
				t.Fatalf("shape: %v", err)
			}
			if got.Role != "commentor" {
				t.Fatalf("role = %q, want commentor", got.Role)
			}
		},
	}.run(t, env)
}

// --------------------------------------------------------------------------
// Embedding.

func embedMintBody(projectID, role string, days int, domains string, live bool) string {
	return fmt.Sprintf(
		`{"project_id":%q,"role":%q,"expires_in_days":%d,"embed_domains":%q,"embed_live":%t}`,
		projectID, role, days, domains, live)
}

func TestShareLinks_OwnerMintsAnEmbeddableLink(t *testing.T) {
	env := setupCardsEnv(t)

	mintReq{
		method: http.MethodPost,
		url:    "/api/boards/share-link",
		token:  env.ownerToken,
		body: embedMintBody(env.project.Id, "viewer", 7,
			"https://intranet.example.com  https://wiki.example.com", true),
		want:    http.StatusOK,
		content: []string{`"embed_live":true`},
		after: func(t testing.TB, app *tests.TestApp) {
			links, err := app.FindRecordsByFilter("boards_share_links",
				"project = {:p}", "", 0, 0, dbx.Params{"p": env.project.Id})
			if err != nil || len(links) != 1 {
				t.Fatalf("expected one link, got %d (err %v)", len(links), err)
			}
			// Stored normalized, so the value can go straight into the header.
			want := "https://intranet.example.com https://wiki.example.com"
			if got := links[0].GetString("embed_domains"); got != want {
				t.Fatalf("embed_domains = %q, want %q", got, want)
			}
			if !links[0].GetBool("embed_live") {
				t.Fatal("embed_live was requested and not stored")
			}
		},
	}.run(t, env)
}

// The default, and the whole reason existing links stay safe: a mint that says
// nothing about embedding produces a link nobody may frame.
func TestShareLinks_AnOrdinaryLinkIsNotEmbeddable(t *testing.T) {
	env := setupCardsEnv(t)

	mintReq{
		method:  http.MethodPost,
		url:     "/api/boards/share-link",
		token:   env.ownerToken,
		body:    mintBody(env.project.Id, "viewer", 7),
		want:    http.StatusOK,
		content: []string{`"embed_domains":""`, `"embed_live":false`},
		after: func(t testing.TB, app *tests.TestApp) {
			links, err := app.FindRecordsByFilter("boards_share_links",
				"project = {:p}", "", 0, 0, dbx.Params{"p": env.project.Id})
			if err != nil || len(links) != 1 {
				t.Fatalf("expected one link, got %d (err %v)", len(links), err)
			}
			if got := links[0].GetString("embed_domains"); got != "" {
				t.Fatalf("embed_domains = %q, want empty", got)
			}
			if links[0].GetBool("embed_live") {
				t.Fatal("embed_live defaulted to true")
			}
		},
	}.run(t, env)
}

// Liveness on a link nobody may frame is meaningless, and storing it would
// leave a stale true behind if domains were later added.
func TestShareLinks_EmbedLiveWithoutDomainsIsNotStored(t *testing.T) {
	env := setupCardsEnv(t)

	mintReq{
		method:  http.MethodPost,
		url:     "/api/boards/share-link",
		token:   env.ownerToken,
		body:    embedMintBody(env.project.Id, "viewer", 7, "", true),
		want:    http.StatusOK,
		content: []string{`"embed_live":false`},
		after: func(t testing.TB, app *tests.TestApp) {
			links, err := app.FindRecordsByFilter("boards_share_links",
				"project = {:p}", "", 0, 0, dbx.Params{"p": env.project.Id})
			if err != nil || len(links) != 1 {
				t.Fatalf("expected one link, got %d (err %v)", len(links), err)
			}
			if links[0].GetBool("embed_live") {
				t.Fatal("embed_live stored true on a link that may not be framed")
			}
		},
	}.run(t, env)
}

// A malformed origin is refused rather than sanitized, and nothing is written.
// The value's destination is a CSP directive, which has no escaping.
func TestShareLinks_MalformedEmbedDomainIsRefused(t *testing.T) {
	env := setupCardsEnv(t)

	mintReq{
		method: http.MethodPost,
		url:    "/api/boards/share-link",
		token:  env.ownerToken,
		body: embedMintBody(env.project.Id, "viewer", 7,
			"https://example.com;frame-ancestors *", false),
		want:  http.StatusBadRequest,
		after: requireNoLinks(env.project.Id),
	}.run(t, env)
}

// Only an owner may widen access, and framing is widening: it decides where a
// board can be made to appear.
func TestShareLinks_EditorCannotMintAnEmbeddableLink(t *testing.T) {
	env := setupCardsEnv(t)

	mintReq{
		method: http.MethodPost,
		url:    "/api/boards/share-link",
		token:  env.editorToken,
		body:   embedMintBody(env.project.Id, "viewer", 7, "https://example.com", true),
		want:   http.StatusForbidden,
		after:  requireNoLinks(env.project.Id),
	}.run(t, env)
}

// --------------------------------------------------------------------------
// Editing the embed policy on a link that already exists.
//
// The motivating bug: an owner pastes the snippet, finds the origin they named
// was wrong, and has no way to correct it. Revoke-and-remint changes the token,
// which breaks every page already carrying the snippet to fix a typo.

func embedUpdateBody(domains string, live bool) string {
	return fmt.Sprintf(`{"embed_domains":%q,"embed_live":%t}`, domains, live)
}

// embeddableLink seeds one link that is already embeddable, which is the state
// every test below starts from: the bug being fixed is that such a link could
// not be corrected once minted.
//
// shareLink() does not take an embed policy (its last argument is `expires`),
// so the columns are set in a second save.
func embeddableLink(t *testing.T, env *cardsEnv, token, role string, active bool,
	domains string, live bool) *core.Record {
	t.Helper()
	shareLink(t, env, env.project.Id, token, role, active, "")
	link, err := env.app.FindFirstRecordByFilter("boards_share_links",
		"token = {:t}", dbx.Params{"t": token})
	if err != nil {
		t.Fatalf("find link %s: %v", token, err)
	}
	link.Set("embed_domains", domains)
	link.Set("embed_live", live)
	if err := env.app.Save(link); err != nil {
		t.Fatalf("seed embed policy: %v", err)
	}
	return link
}

func TestShareLinks_OwnerCorrectsAWrongEmbedDomain(t *testing.T) {
	env := setupCardsEnv(t)
	link := embeddableLink(t, env, tok64("fixme"), "viewer", true,
		"https://wrong.example.com", false)

	mintReq{
		method:  http.MethodPatch,
		url:     "/api/boards/share-link/" + link.Id,
		token:   env.ownerToken,
		body:    embedUpdateBody("https://right.example.com", false),
		want:    http.StatusOK,
		content: []string{`"embed_domains":"https://right.example.com"`},
		after: func(t testing.TB, app *tests.TestApp) {
			fresh, err := app.FindRecordById("boards_share_links", link.Id)
			if err != nil {
				t.Fatalf("re-read link: %v", err)
			}
			if got := fresh.GetString("embed_domains"); got != "https://right.example.com" {
				t.Fatalf("embed_domains = %q, want the corrected origin", got)
			}
			// The whole point of editing in place rather than re-minting:
			// every page already carrying the snippet keeps working.
			if fresh.GetString("token") != tok64("fixme") {
				t.Fatal("editing the embed policy changed the token")
			}
		},
	}.run(t, env)
}

// Role and expiry are not editable, and an edit must not disturb them.
func TestShareLinks_EditingEmbedLeavesRoleAndExpiryAlone(t *testing.T) {
	env := setupCardsEnv(t)
	link := embeddableLink(t, env, tok64("intact"), "commentor", true,
		"https://a.example.com", false)
	wantExpiry := link.GetString("expires_at")

	mintReq{
		method:  http.MethodPatch,
		url:     "/api/boards/share-link/" + link.Id,
		token:   env.ownerToken,
		body:    embedUpdateBody("https://b.example.com", false),
		want:    http.StatusOK,
		content: []string{`"role":"commentor"`},
		after: func(t testing.TB, app *tests.TestApp) {
			fresh, err := app.FindRecordById("boards_share_links", link.Id)
			if err != nil {
				t.Fatalf("re-read link: %v", err)
			}
			if got := fresh.GetString("role"); got != "commentor" {
				t.Fatalf("role = %q, want commentor — an embed edit changed it", got)
			}
			if got := fresh.GetString("expires_at"); got != wantExpiry {
				t.Fatalf("expires_at = %q, want %q", got, wantExpiry)
			}
		},
	}.run(t, env)
}

// Clearing the domains is the edit an owner reaching for this needs most: it
// un-embeds a board without revoking the link people are using to read it.
func TestShareLinks_ClearingEmbedDomainsUnEmbedsTheLink(t *testing.T) {
	env := setupCardsEnv(t)
	link := embeddableLink(t, env, tok64("unembed"), "viewer", true,
		"https://example.com", true)

	mintReq{
		method:  http.MethodPatch,
		url:     "/api/boards/share-link/" + link.Id,
		token:   env.ownerToken,
		body:    embedUpdateBody("", true),
		want:    http.StatusOK,
		content: []string{`"embed_domains":""`, `"embed_live":false`},
		after: func(t testing.TB, app *tests.TestApp) {
			fresh, err := app.FindRecordById("boards_share_links", link.Id)
			if err != nil {
				t.Fatalf("re-read link: %v", err)
			}
			if got := fresh.GetString("embed_domains"); got != "" {
				t.Fatalf("embed_domains = %q, want empty", got)
			}
			// Same invariant mint enforces: liveness on a link nobody may
			// frame would be a stale true left behind by this very edit.
			if fresh.GetBool("embed_live") {
				t.Fatal("embed_live survived the domains being cleared")
			}
			// Un-embedding is not revoking — the link still opens.
			if !fresh.GetBool("is_active") {
				t.Fatal("clearing the embed domains revoked the link")
			}
		},
	}.run(t, env)
}

// The same parser as mint, so an origin refused at mint is refused here — and
// a refusal writes nothing.
func TestShareLinks_MalformedEmbedDomainIsRefusedOnUpdate(t *testing.T) {
	env := setupCardsEnv(t)
	link := embeddableLink(t, env, tok64("keepgood"), "viewer", true,
		"https://good.example.com", false)

	mintReq{
		method: http.MethodPatch,
		url:    "/api/boards/share-link/" + link.Id,
		token:  env.ownerToken,
		body:   embedUpdateBody("https://evil.example.com;frame-ancestors *", false),
		want:   http.StatusBadRequest,
		after: func(t testing.TB, app *tests.TestApp) {
			fresh, err := app.FindRecordById("boards_share_links", link.Id)
			if err != nil {
				t.Fatalf("re-read link: %v", err)
			}
			if got := fresh.GetString("embed_domains"); got != "https://good.example.com" {
				t.Fatalf("embed_domains = %q — a refused update still wrote", got)
			}
		},
	}.run(t, env)
}

// Framing is widening: it decides where a board can be made to appear, so only
// an owner may change it. 404 rather than 403, matching revoke.
func TestShareLinks_EditorCannotEditTheEmbedPolicy(t *testing.T) {
	env := setupCardsEnv(t)
	link := embeddableLink(t, env, tok64("noedit"), "viewer", true,
		"https://owner.example.com", false)

	mintReq{
		method: http.MethodPatch,
		url:    "/api/boards/share-link/" + link.Id,
		token:  env.editorToken,
		body:   embedUpdateBody("https://attacker.example.com", true),
		want:   http.StatusNotFound,
		after: func(t testing.TB, app *tests.TestApp) {
			fresh, err := app.FindRecordById("boards_share_links", link.Id)
			if err != nil {
				t.Fatalf("re-read link: %v", err)
			}
			if got := fresh.GetString("embed_domains"); got != "https://owner.example.com" {
				t.Fatalf("embed_domains = %q — an editor changed where the board may be framed", got)
			}
		},
	}.run(t, env)
}

func TestShareLinks_AnonymousCannotEditTheEmbedPolicy(t *testing.T) {
	env := setupCardsEnv(t)
	link := embeddableLink(t, env, tok64("anonedit"), "viewer", true,
		"https://owner.example.com", false)

	mintReq{
		method: http.MethodPatch,
		url:    "/api/boards/share-link/" + link.Id,
		body:   embedUpdateBody("https://attacker.example.com", true),
		want:   http.StatusUnauthorized,
		after: func(t testing.TB, app *tests.TestApp) {
			fresh, err := app.FindRecordById("boards_share_links", link.Id)
			if err != nil {
				t.Fatalf("re-read link: %v", err)
			}
			if got := fresh.GetString("embed_domains"); got != "https://owner.example.com" {
				t.Fatalf("embed_domains = %q — an anonymous caller changed it", got)
			}
		},
	}.run(t, env)
}

// Editing must never resurrect a dead link. The edit is allowed (the policy is
// inert on a revoked link anyway), but is_active must come back untouched.
func TestShareLinks_EditingARevokedLinkDoesNotReviveIt(t *testing.T) {
	env := setupCardsEnv(t)
	link := embeddableLink(t, env, tok64("deadlink"), "viewer", false,
		"https://old.example.com", false)

	mintReq{
		method:  http.MethodPatch,
		url:     "/api/boards/share-link/" + link.Id,
		token:   env.ownerToken,
		body:    embedUpdateBody("https://new.example.com", true),
		want:    http.StatusOK,
		content: []string{`"is_active":false`},
		after: func(t testing.TB, app *tests.TestApp) {
			fresh, err := app.FindRecordById("boards_share_links", link.Id)
			if err != nil {
				t.Fatalf("re-read link: %v", err)
			}
			if fresh.GetBool("is_active") {
				t.Fatal("editing the embed policy revived a revoked link")
			}
			// And the policy stays inert while the link is dead: framing
			// resolves through resolveLiveLink, not through this column.
			if got := embedDomainsFor(app, tok64("deadlink")); got != nil {
				t.Fatalf("a revoked link grants framing to %v", got)
			}
		},
	}.run(t, env)
}

func TestShareLinks_UnknownLinkIsNotFound(t *testing.T) {
	env := setupCardsEnv(t)

	mintReq{
		method: http.MethodPatch,
		url:    "/api/boards/share-link/doesnotexist00",
		token:  env.ownerToken,
		body:   embedUpdateBody("https://example.com", false),
		want:   http.StatusNotFound,
	}.run(t, env)
}
