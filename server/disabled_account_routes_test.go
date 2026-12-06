package boards

import (
	"net/http"
	"testing"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"ganigeorgiev.com/pocketbase/pocketbase/tests"
	"github.com/pocketbase/dbx"
)

// Every authenticated boards route refuses a disabled account. A raw route runs
// no collection rules, so the `@request.auth.disabled != true` clause every
// boards rule carries does not apply, and a token minted before the account was
// disabled keeps working until it expires. Each test below uses a caller who
// passes the handler's own checks, so only the disabled flag can refuse them.

func disableAccount(t *testing.T, app core.App, user *core.Record) {
	t.Helper()
	user.Set("disabled", true)
	if err := app.Save(user); err != nil {
		t.Fatalf("disable the account: %v", err)
	}
}

func TestMoveCard_DisabledAccountForbidden(t *testing.T) {
	env := setupMoveEnv(t)
	disableAccount(t, env.app, env.editor)

	req{
		method: http.MethodPost,
		url:    "/api/boards/cards/" + env.card.Id + "/move",
		token:  env.editorToken,
		body:   moveBody(env),
		want:   http.StatusForbidden,
		before: mountCardRoutes,
		after: func(t testing.TB, app *tests.TestApp) {
			card, _ := app.FindRecordById("boards_cards", env.card.Id)
			if card.GetString("project") != env.project.Id {
				t.Fatal("a disabled account moved the card")
			}
		},
	}.run(t, env.cardsEnv)
}

func TestStartSprintEndpoint_DisabledAccountForbidden(t *testing.T) {
	env := setupLifecycleEnv(t)
	sprint := cardsSprint(t, env.app, env.project, "Sprint one", "a0")
	disableAccount(t, env.app, env.editor)

	req{
		method: http.MethodPost,
		url:    "/api/boards/sprints/" + sprint.Id + "/start",
		token:  env.editorToken,
		body:   `{"start":"2026-09-07","end":"2026-09-20","goal":"Ship it"}`,
		want:   http.StatusForbidden,
		before: mountSprintRoutes,
		after: func(t testing.TB, app *tests.TestApp) {
			s, _ := app.FindRecordById("boards_sprints", sprint.Id)
			if s.GetString("state") != sprintPlanned {
				t.Fatal("a disabled account started the sprint")
			}
		},
	}.run(t, env.cardsEnv)
}

func TestCompleteSprintEndpoint_DisabledAccountForbidden(t *testing.T) {
	env := setupLifecycleEnv(t)
	sprint, _, _, _ := seedActive(t, env)
	disableAccount(t, env.app, env.editor)

	req{
		method: http.MethodPost,
		url:    "/api/boards/sprints/" + sprint.Id + "/complete",
		token:  env.editorToken,
		body:   `{"unfinished":"backlog"}`,
		want:   http.StatusForbidden,
		before: mountSprintRoutes,
		after: func(t testing.TB, app *tests.TestApp) {
			s, _ := app.FindRecordById("boards_sprints", sprint.Id)
			if s.GetString("state") != sprintActive {
				t.Fatal("a disabled account completed the sprint")
			}
		},
	}.run(t, env.cardsEnv)
}

func TestShareLinks_DisabledAccountCannotMint(t *testing.T) {
	env := setupCardsEnv(t)
	disableAccount(t, env.app, env.owner)

	mintReq{
		method: http.MethodPost,
		url:    "/api/boards/share-link",
		token:  env.ownerToken,
		body:   mintBody(env.project.Id, "viewer", 7),
		want:   http.StatusForbidden,
		after:  requireNoLinks(env.project.Id),
	}.run(t, env)
}

func TestShareLinks_DisabledAccountCannotList(t *testing.T) {
	env := setupCardsEnv(t)
	shareLink(t, env, env.project.Id, tok64("listme"), "viewer", true, "")
	disableAccount(t, env.app, env.owner)

	mintReq{
		method:     http.MethodGet,
		url:        "/api/boards/share-links?project_id=" + env.project.Id,
		token:      env.ownerToken,
		want:       http.StatusForbidden,
		notContent: []string{tok64("listme")},
	}.run(t, env)
}

func TestShareLinks_DisabledAccountCannotEdit(t *testing.T) {
	env := setupCardsEnv(t)
	link := embeddableLink(t, env, tok64("fixme"), "viewer", true,
		"https://wrong.example.com", false)
	disableAccount(t, env.app, env.owner)

	mintReq{
		method: http.MethodPatch,
		url:    "/api/boards/share-link/" + link.Id,
		token:  env.ownerToken,
		body:   embedUpdateBody("https://right.example.com", false),
		want:   http.StatusForbidden,
		after: func(t testing.TB, app *tests.TestApp) {
			fresh, _ := app.FindRecordById("boards_share_links", link.Id)
			if fresh.GetString("embed_domains") != "https://wrong.example.com" {
				t.Fatal("a disabled account edited the link")
			}
		},
	}.run(t, env)
}

func TestShareLinks_DisabledAccountCannotRevoke(t *testing.T) {
	env := setupCardsEnv(t)
	shareLink(t, env, env.project.Id, tok64("keepme"), "viewer", true, "")
	link, err := env.app.FindFirstRecordByFilter("boards_share_links",
		"project = {:p}", dbx.Params{"p": env.project.Id})
	if err != nil {
		t.Fatalf("find link: %v", err)
	}
	disableAccount(t, env.app, env.owner)

	mintReq{
		method: http.MethodDelete,
		url:    "/api/boards/share-link/" + link.Id,
		token:  env.ownerToken,
		want:   http.StatusForbidden,
		after: func(t testing.TB, app *tests.TestApp) {
			fresh, _ := app.FindRecordById("boards_share_links", link.Id)
			if !fresh.GetBool("is_active") {
				t.Fatal("a disabled account revoked the link")
			}
		},
	}.run(t, env)
}
