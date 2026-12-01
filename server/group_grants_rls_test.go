package boards

import (
	"net/http"
	"testing"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"ganigeorgiev.com/pocketbase/pocketbase/tests"
)

// The three row kinds on boards_project_members, through the API as the
// project owner:
//   - grant (group set, user empty): owner may create, re-role, delete; never owner role
//   - derived (both set): owner may not create, update or delete
//   - direct: unchanged behaviour (covered elsewhere)
// Derived rows still satisfy the roster and content rules, so a group member
// reads the project like a direct member.
//
// One ApiScenario (== one top-level Test func with a fresh env) per case, per
// the package convention in rls_setup_test.go: ApiScenario.Test re-triggers
// OnServe, and two scenarios against the SAME app panic on duplicate route
// registration — so a single env/app must not back more than one req.run.

func TestGroupGrantRules_OwnerCreatesAViewerGrant(t *testing.T) {
	env := setupCardsEnv(t)
	g := cardsGroup(t, env.app, "keepers")

	req{
		method:  http.MethodPost,
		url:     "/api/collections/boards_project_members/records",
		token:   env.ownerToken,
		body:    `{"project":"` + env.project.Id + `","group":"` + g.Id + `","role":"viewer"}`,
		want:    http.StatusOK,
		content: []string{`"group":"` + g.Id + `"`, `"user":""`},
	}.run(t, env)
}

func TestGroupGrantRules_OwnerMayNotGrantOwnerRoleToAGroup(t *testing.T) {
	env := setupCardsEnv(t)
	g := cardsGroup(t, env.app, "keepers")

	req{
		method: http.MethodPost,
		url:    "/api/collections/boards_project_members/records",
		token:  env.ownerToken,
		body:   `{"project":"` + env.project.Id + `","group":"` + g.Id + `","role":"owner"}`,
		want:   http.StatusBadRequest,
	}.run(t, env)
}

func TestGroupGrantRules_NobodyMayCreateADerivedRowThroughTheAPI(t *testing.T) {
	env := setupCardsEnv(t)
	g := cardsGroup(t, env.app, "keepers")

	req{
		method: http.MethodPost,
		url:    "/api/collections/boards_project_members/records",
		token:  env.ownerToken,
		body:   `{"project":"` + env.project.Id + `","group":"` + g.Id + `","user":"` + env.outsider.Id + `","role":"viewer"}`,
		want:   http.StatusBadRequest,
	}.run(t, env)
}

func TestGroupGrantRules_DerivedRowIsReadByItsUserAndUntouchableByTheOwner(t *testing.T) {
	env := setupCardsEnv(t)
	g := cardsGroup(t, env.app, "keepers")

	// Written as core would: superuser context, both fields set.
	col, err := env.app.FindCollectionByNameOrId("boards_project_members")
	if err != nil {
		t.Fatalf("find boards_project_members: %v", err)
	}
	derived := core.NewRecord(col)
	derived.Set("project", env.project.Id)
	derived.Set("group", g.Id)
	derived.Set("user", env.outsider.Id)
	derived.Set("role", "viewer")
	if err := env.app.Save(derived); err != nil {
		t.Fatalf("save derived: %v", err)
	}

	req{
		method:  http.MethodGet,
		url:     "/api/collections/boards_projects/records/" + env.project.Id,
		token:   env.outsiderToken,
		want:    http.StatusOK,
		content: []string{env.project.Id},
	}.run(t, env)
}

// The bug this guards: PocketBase evaluates an UPDATE rule's bare field names
// against the STORED row, not the submitted body (the same reason
// pinProject/pinUser/pinGroup compare @request.body.x to bare x). A
// groupNeverOwner clause written as a bare `role != "owner"` would therefore
// check the OLD role and let a PATCH re-role a grant to owner. The migration's
// update rule must read @request.body.role explicitly.
func TestGroupGrantRules_OwnerCannotRePromoteAGroupGrantToOwner(t *testing.T) {
	env := setupCardsEnv(t)
	g := cardsGroup(t, env.app, "keepers")
	grant := cardsGroupGrant(t, env.app, env.project, g, "viewer")

	req{
		method: http.MethodPatch,
		url:    "/api/collections/boards_project_members/records/" + grant.Id,
		token:  env.ownerToken,
		body:   `{"role":"owner"}`,
		want:   http.StatusNotFound,
		after: func(t testing.TB, app *tests.TestApp) {
			fresh, err := app.FindRecordById("boards_project_members", grant.Id)
			if err != nil {
				t.Fatalf("re-read grant: %v", err)
			}
			if got := fresh.GetString("role"); got != "viewer" {
				t.Fatalf("grant role = %q, want %q — the re-promotion landed despite the refusal", got, "viewer")
			}
		},
	}.run(t, env)
}

// The positive case alongside it: an owner may still re-role a grant to any
// NON-owner role. Without this, a fix that blocked owner-only by accident
// (e.g. blocking every update once a group is set) would pass the negative
// test above for the wrong reason.
func TestGroupGrantRules_OwnerMayRepromoteAGroupGrantToEditor(t *testing.T) {
	env := setupCardsEnv(t)
	g := cardsGroup(t, env.app, "keepers")
	grant := cardsGroupGrant(t, env.app, env.project, g, "viewer")

	req{
		method:  http.MethodPatch,
		url:     "/api/collections/boards_project_members/records/" + grant.Id,
		token:   env.ownerToken,
		body:    `{"role":"editor"}`,
		want:    http.StatusOK,
		content: []string{`"role":"editor"`},
	}.run(t, env)
}

func TestGroupGrantRules_OwnerCannotUpdateADerivedRow(t *testing.T) {
	env := setupCardsEnv(t)
	g := cardsGroup(t, env.app, "keepers")

	col, err := env.app.FindCollectionByNameOrId("boards_project_members")
	if err != nil {
		t.Fatalf("find boards_project_members: %v", err)
	}
	derived := core.NewRecord(col)
	derived.Set("project", env.project.Id)
	derived.Set("group", g.Id)
	derived.Set("user", env.outsider.Id)
	derived.Set("role", "viewer")
	if err := env.app.Save(derived); err != nil {
		t.Fatalf("save derived: %v", err)
	}

	req{
		method: http.MethodPatch,
		url:    "/api/collections/boards_project_members/records/" + derived.Id,
		token:  env.ownerToken,
		body:   `{"role":"editor"}`,
		want:   http.StatusNotFound,
	}.run(t, env)
}

func TestGroupGrantRules_OwnerCannotDeleteADerivedRow(t *testing.T) {
	env := setupCardsEnv(t)
	g := cardsGroup(t, env.app, "keepers")

	col, err := env.app.FindCollectionByNameOrId("boards_project_members")
	if err != nil {
		t.Fatalf("find boards_project_members: %v", err)
	}
	derived := core.NewRecord(col)
	derived.Set("project", env.project.Id)
	derived.Set("group", g.Id)
	derived.Set("user", env.outsider.Id)
	derived.Set("role", "viewer")
	if err := env.app.Save(derived); err != nil {
		t.Fatalf("save derived: %v", err)
	}

	req{
		method: http.MethodDelete,
		url:    "/api/collections/boards_project_members/records/" + derived.Id,
		token:  env.ownerToken,
		want:   http.StatusNotFound,
	}.run(t, env)
}
