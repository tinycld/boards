package boards

import (
	"encoding/json"
	"net/http"
	"strings"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"github.com/pocketbase/dbx"
	"tinycld.org/core/yjsdoc"
)

// Moving a card to ANOTHER board.
//
// A within-board move is one PATCH the rules admit. A cross-board move is not
// expressible from the client at all: boards_cards.update pins `project`
// (1980000000, trap 2), and every child row — checklist items, comments,
// attachments — carries the same denormalized `project` behind the same pin.
// So the move is an endpoint that does the whole thing in one transaction
// with the DAO, which bypasses rules, and restates the authorization in Go:
// a writer on the source board AND a writer on the target.
//
// What travels: the card and everything under it. What is REMAPPED: labels
// match the target board's labels by name (case-insensitive) and the rest are
// dropped; assignees and the reporter stay only if they are members of the
// target. What is REISSUED: the number — card_number.go re-keys on a project
// change, so OTTER-12 becomes FOX-31 and the old key is simply gone.
//
// The description lives in the SOURCE board's realtime document while that
// board is open. The room is flushed first so the record is current, then the
// source's baseline is set to what was flushed so later flushes skip the
// lingering fragment, and the target room — if open — is seeded with the
// card's fragment and told about it. A closed target room seeds from the
// record at its next bootstrap, like every other card.

type moveCardRequest struct {
	ProjectID string `json:"project_id"`
	ListID    string `json:"list_id"`
	Position  string `json:"position"`
	// What to do with the card's sub-task family, when it has one:
	// "move" brings the children along, "unlink" leaves them behind.
	//
	// Deliberately has NO default that silently picks one. A sub-task family is
	// the user's structure, and both answers are destructive in a way they
	// cannot see from the move dialog — either work leaves the board they were
	// looking at, or a family they built quietly comes apart. The client asks,
	// and a card with no family needs no answer at all (see familyChoice).
	Family string `json:"family"`
	// What to do with the card's epic, when it has one: "move" recreates the
	// epic on the target board by name and files the card under it, "unlink"
	// leaves the card unfiled.
	//
	// Asks rather than defaulting, for the reason `family` does: both answers
	// lose something the user cannot see from the move dialog — either the
	// card drops out of a plan they were tracking, or the target board gains
	// an epic they did not make. A card with no epic needs no answer (see
	// epicChoice).
	Epic string `json:"epic"`
}

const (
	familyMove   = "move"
	familyUnlink = "unlink"
	epicMove     = "move"
	epicUnlink   = "unlink"
)

type moveCardResponse struct {
	Card          map[string]any `json:"card"`
	PreviousKey   string         `json:"previous_key"`
	DroppedLabels []string       `json:"dropped_labels"`
	// How the family was handled, so the client can say what happened rather
	// than guessing from what it asked for.
	MovedChildren    int  `json:"moved_children"`
	OrphanedChildren int  `json:"orphaned_children"`
	ClearedParent    bool `json:"cleared_parent"`
	// How the epic was handled. `MovedEpic` names the epic on the TARGET board
	// when one was matched or created, so the client can say which plan the
	// card landed in rather than guessing from what it asked for.
	MovedEpic   string `json:"moved_epic"`
	ClearedEpic bool   `json:"cleared_epic"`
	CreatedEpic bool   `json:"created_epic"`
	// Whether the card left a sprint. Never asked, unlike the epic: a sprint
	// is a dated slice of ONE board's plan, so there is nothing on the target
	// to carry it to — the card goes to the target's backlog and the source
	// sprint's rollup drops it. Reported so the client can say so.
	ClearedSprint bool `json:"cleared_sprint"`
}

// boardRealtime is what registerRealtime hands the endpoint: enough to flush
// the source room and seed the target's document.
type boardRealtime struct {
	state    *boardDocState
	runtime  *yjsdoc.Runtime
	flushNow func(roomID string) error
}

// moveFamily settles what happens to the moved card's sub-tasks.
//
// UNLINK orphans them: each child's `parent` is cleared where it stands, with a
// history row, and it stays on the source board as an ordinary top-level card.
// Nothing is deleted — a sub-task is real work, and the relation deliberately
// does not cascade.
//
// MOVE carries them across, re-stamping `project`/`list` and re-keying each one
// through the same card_number.go update hook the parent goes through. Their
// own children do not need considering: the depth cap is one level, so a child
// has none.
//
// What a moved child does NOT get, and the asymmetry is deliberate: its labels
// are dropped rather than remapped, and its non-member assignees are cleared.
// A child follows its parent as a unit of work, not as a second full move —
// remapping every child's labels would make one drag a silent bulk edit across
// two boards, which is not what "bring the sub-tasks" reads as.
func moveFamily(
	tx core.App,
	actorID string,
	children []*core.Record,
	body moveCardRequest,
	cardID string,
) error {
	for _, child := range children {
		// This function writes the child's relation history itself, with the
		// actor the request hooks never captured (activity.go).
		release := ownRelationHistory(child)
		defer release()
		if body.Family == familyUnlink {
			child.Set("parent", "")
			if err := tx.Save(child); err != nil {
				return err
			}
			writeActivity(tx, child, actorID, "parent", cardID, "")
			continue
		}

		previousKey := ""
		if slugRow, err := tx.FindRecordById("boards_projects", child.GetString("project")); err == nil {
			previousKey = formatCardKey(slugRow.GetString("slug"), child.GetInt("number"))
		}
		child.Set("project", body.ProjectID)
		child.Set("list", body.ListID)
		// The sprint is per board, like the parent: it cannot follow.
		if sprint := child.GetString("sprint"); sprint != "" {
			child.Set("sprint", "")
			writeActivity(tx, child, actorID, "sprint", sprint, "")
		}
		child.Set("labels", []string{})
		child.Set("assignees", membersOnly(tx, body.ProjectID, child.GetStringSlice("assignees")))
		if reporter := child.GetString("reporter"); reporter != "" &&
			len(membersOnly(tx, body.ProjectID, []string{reporter})) == 0 {
			child.Set("reporter", "")
		}
		if err := tx.Save(child); err != nil {
			return err
		}
		// The child's own rows carry the denormalized project too.
		for _, collection := range []string{"boards_checklist_items", "boards_comments", "boards_attachments", "boards_comment_reactions", "boards_pr_links", "boards_activity", "boards_card_watchers"} {
			rows, err := tx.FindRecordsByFilter(
				collection, "card = {:card}", "", 0, 0, dbx.Params{"card": child.Id})
			if err != nil {
				return err
			}
			for _, row := range rows {
				row.Set("project", body.ProjectID)
				if err := tx.Save(row); err != nil {
					return err
				}
			}
		}
		writeActivity(tx, child, actorID, "moved_board", previousKey, "")
	}
	return nil
}

func isProjectWriter(app core.App, projectID, userID string) bool {
	if projectID == "" || userID == "" {
		return false
	}
	n, err := app.CountRecords("boards_project_members", dbx.And(
		dbx.HashExp{"project": projectID, "user": userID},
		dbx.In("role", "owner", "editor"),
	))
	return err == nil && n > 0
}

func bindCardRoutes(e *core.ServeEvent, rt *boardRealtime) {
	e.Router.POST("/api/boards/cards/{id}/move", func(re *core.RequestEvent) error {
		return handleMoveCard(e.App, rt, re)
	}).BindFunc(requireEnabledAuth)
}

func handleMoveCard(app core.App, rt *boardRealtime, re *core.RequestEvent) error {
	var body moveCardRequest
	if err := json.NewDecoder(re.Request.Body).Decode(&body); err != nil {
		return re.BadRequestError("invalid request body", nil)
	}
	if body.ProjectID == "" || body.ListID == "" || strings.TrimSpace(body.Position) == "" {
		return re.BadRequestError("project_id, list_id and position are required", nil)
	}

	cardID := re.Request.PathValue("id")
	card, err := app.FindRecordById("boards_cards", cardID)
	if err != nil {
		return re.NotFoundError("card not found", nil)
	}
	source := card.GetString("project")
	// A non-member of the source cannot tell the card exists: 404, the same
	// answer the rules give a read.
	if !isProjectWriter(app, source, re.Auth.Id) {
		if member, _ := app.CountRecords("boards_project_members",
			dbx.HashExp{"project": source, "user": re.Auth.Id}); member == 0 {
			return re.NotFoundError("card not found", nil)
		}
		return re.ForbiddenError("only an editor or owner can move a card", nil)
	}
	if source == body.ProjectID {
		return re.BadRequestError("the card is already on that board; use an ordinary move", nil)
	}
	if !isProjectWriter(app, body.ProjectID, re.Auth.Id) {
		return re.ForbiddenError("you cannot add cards to that board", nil)
	}
	list, err := app.FindRecordById("boards_lists", body.ListID)
	if err != nil || list.GetString("project") != body.ProjectID {
		return re.BadRequestError("list_id must name a list on the target board", nil)
	}

	// The sub-task family. A card's `parent` cannot survive the move under any
	// answer — the same-board pin (1980000015) admits no cross-board parent —
	// so the only real question is what happens to its CHILDREN.
	children, err := app.FindRecordsByFilter(
		"boards_cards", "parent = {:card}", "", 0, 0, dbx.Params{"card": cardID})
	if err != nil {
		return re.InternalServerError("failed to read the card's sub-tasks", err)
	}
	hasFamily := len(children) > 0 || card.GetString("parent") != ""
	if hasFamily && body.Family != familyMove && body.Family != familyUnlink {
		return re.BadRequestError(
			`this card is part of a sub-task family; family must be "move" or "unlink"`, nil)
	}

	// The epic, asked the same way and for the same reason. An epic id is
	// board-scoped (the same-board pin, 1980000017), so it cannot survive the
	// move as-is — the only question is whether the plan comes along.
	sourceEpic := card.GetString("epic")
	if sourceEpic != "" && body.Epic != epicMove && body.Epic != epicUnlink {
		return re.BadRequestError(
			`this card is filed under an epic; epic must be "move" or "unlink"`, nil)
	}

	// The description is current only once the source room has flushed.
	if rt != nil && rt.flushNow != nil {
		if err := rt.flushNow(source); err != nil {
			activityLog.Warn("move: source flush failed", "card", cardID, "error", err)
		}
		card, err = app.FindRecordById("boards_cards", cardID)
		if err != nil {
			return re.NotFoundError("card not found", nil)
		}
	}

	previousKey := ""
	if slugRow, err := app.FindRecordById("boards_projects", source); err == nil {
		previousKey = formatCardKey(slugRow.GetString("slug"), card.GetInt("number"))
	}

	kept, dropped := remapLabels(app, card.GetStringSlice("labels"), body.ProjectID)
	assignees := membersOnly(app, body.ProjectID, card.GetStringSlice("assignees"))
	reporter := card.GetString("reporter")
	if reporter != "" && len(membersOnly(app, body.ProjectID, []string{reporter})) == 0 {
		reporter = ""
	}

	clearedParent := card.GetString("parent") != ""
	movedChildren, orphanedChildren := 0, 0
	if body.Family == familyMove {
		movedChildren = len(children)
	} else {
		orphanedChildren = len(children)
	}

	movedEpic, createdEpic := "", false
	clearedEpic := sourceEpic != "" && body.Epic == epicUnlink
	sourceSprint := card.GetString("sprint")

	// The parent, epic and sprint rows are written below with the caller's
	// id; without this mark the after-success diff would write each again,
	// unattributed (activity.go).
	release := ownRelationHistory(card)
	defer release()

	err = app.RunInTransaction(func(tx core.App) error {
		// Inside the transaction: "move" can CREATE an epic on the target
		// board, and a create that survived a failed move would leave an empty
		// epic behind on a board nobody asked to change.
		targetEpic, created, epicErr := resolveTargetEpic(tx, sourceEpic, body.ProjectID, body.Epic)
		if epicErr != nil {
			return epicErr
		}
		movedEpic, createdEpic = targetEpic, created

		card.Set("project", body.ProjectID)
		card.Set("list", body.ListID)
		card.Set("position", body.Position)
		card.Set("labels", kept)
		card.Set("assignees", assignees)
		card.Set("reporter", reporter)
		// The epic is repointed at the target board's equivalent, or cleared.
		// Either way the stored id changes, because an epic id is board-scoped
		// and the same-board pin admits no cross-board epic. History records it
		// like any other re-filing.
		if sourceEpic != "" {
			card.Set("epic", targetEpic)
			writeActivity(tx, card, re.Auth.Id, "epic", sourceEpic, targetEpic)
		}
		// The card's own parent stays behind whatever the answer: the
		// same-board pin admits no cross-board parent, so there is nothing to
		// carry it to. Recorded in history like any other un-parenting.
		if clearedParent {
			previousParent := card.GetString("parent")
			card.Set("parent", "")
			writeActivity(tx, card, re.Auth.Id, "parent", previousParent, "")
		}
		// A sprint is one board's dated plan, so it cannot follow the card
		// under any answer; the card lands in the target's backlog.
		if sourceSprint != "" {
			card.Set("sprint", "")
			writeActivity(tx, card, re.Auth.Id, "sprint", sourceSprint, "")
		}
		if err := tx.Save(card); err != nil {
			return err
		}
		if err := moveFamily(tx, re.Auth.Id, children, body, cardID); err != nil {
			return err
		}
		// Both reactions tables belong in this list for the same reason the
		// rest do — a reaction row carries `project`, and its read rule
		// resolves membership through it, so a row left naming the source
		// board becomes unreadable to everyone on the target.
		// boards_comment_reactions was once left out and shipped exactly that
		// bug; boards_card_reactions is here from the start. boards_pr_links
		// carries the same denormalized `project` for the same reason.
		for _, child := range []string{"boards_checklist_items", "boards_comments", "boards_attachments", "boards_comment_reactions", "boards_card_reactions", "boards_pr_links", "boards_activity", "boards_card_watchers"} {
			rows, err := tx.FindRecordsByFilter(child, "card = {:card}", "", 0, 0, dbx.Params{"card": cardID})
			if err != nil {
				return err
			}
			for _, row := range rows {
				row.Set("project", body.ProjectID)
				if err := tx.Save(row); err != nil {
					return err
				}
			}
		}
		// Watchers who cannot see the target board must not keep following.
		watchers, err := tx.FindRecordsByFilter("boards_card_watchers", "card = {:card}", "", 0, 0, dbx.Params{"card": cardID})
		if err != nil {
			return err
		}
		for _, w := range watchers {
			if len(membersOnly(tx, body.ProjectID, []string{w.GetString("user")})) == 0 {
				if err := tx.Delete(w); err != nil {
					return err
				}
			}
		}
		writeActivity(tx, card, re.Auth.Id, "moved_board", previousKey, "")
		return nil
	})
	if err != nil {
		return re.InternalServerError("failed to move card", err)
	}

	handoffDescription(app, rt, source, body.ProjectID, card)

	fresh, err := app.FindRecordById("boards_cards", cardID)
	if err != nil {
		return re.InternalServerError("failed to reload card", err)
	}
	return re.JSON(http.StatusOK, moveCardResponse{
		Card:             fresh.PublicExport(),
		PreviousKey:      previousKey,
		DroppedLabels:    dropped,
		MovedChildren:    movedChildren,
		OrphanedChildren: orphanedChildren,
		ClearedParent:    clearedParent,
		MovedEpic:        movedEpic,
		ClearedEpic:      clearedEpic,
		CreatedEpic:      createdEpic,
		ClearedSprint:    sourceSprint != "",
	})
}

// remapLabels matches the card's labels to the target board's by name.
func remapLabels(app core.App, labelIDs []string, targetProject string) (kept []string, droppedNames []string) {
	kept = []string{}
	droppedNames = []string{}
	if len(labelIDs) == 0 {
		return kept, droppedNames
	}
	targets, err := app.FindRecordsByFilter("boards_labels", "project = {:p}", "", 0, 0, dbx.Params{"p": targetProject})
	if err != nil {
		return kept, droppedNames
	}
	byName := map[string]string{}
	for _, t := range targets {
		byName[strings.ToLower(strings.TrimSpace(t.GetString("name")))] = t.Id
	}
	for _, id := range labelIDs {
		label, err := app.FindRecordById("boards_labels", id)
		if err != nil {
			continue
		}
		name := label.GetString("name")
		if target, ok := byName[strings.ToLower(strings.TrimSpace(name))]; ok {
			kept = append(kept, target)
		} else {
			droppedNames = append(droppedNames, name)
		}
	}
	return kept, droppedNames
}

// resolveTargetEpic settles which epic on the TARGET board the moved card
// should be filed under, creating one if the answer was "move" and the target
// has no epic by that name.
//
// Matched by NAME, case- and space-insensitively, exactly as remapLabels does
// — and for the same reason: an epic id is board-scoped, so the id itself
// cannot cross, and a name is the only thing the two boards share. Where this
// DIVERGES from remapLabels is the miss: a label with no counterpart is
// dropped, because a label is a tag and losing one is visible and cheap. An
// epic is a plan the card belongs to, and silently unfiling it is the outcome
// the "move" answer exists to avoid — so a miss creates the epic instead.
//
// The created epic carries the source epic's title and color and nothing else:
// not its description (which may name work that did not come along) and not
// its points, which the rollup recomputes from the cards actually filed under
// it.
//
// Returns ("", false, nil) when there is nothing to do — no source epic, or
// the answer was "unlink".
func resolveTargetEpic(
	app core.App, sourceEpicID, targetProject, answer string,
) (epicID string, created bool, err error) {
	if sourceEpicID == "" || answer != epicMove {
		return "", false, nil
	}
	source, err := app.FindRecordById("boards_epics", sourceEpicID)
	if err != nil {
		// A dangling epic id — the row was deleted, which orphans rather than
		// cascades. Nothing to carry, and not an error.
		return "", false, nil
	}
	title := source.GetString("title")
	key := strings.ToLower(strings.TrimSpace(title))

	existing, err := app.FindRecordsByFilter(
		"boards_epics", "project = {:p}", "", 0, 0, dbx.Params{"p": targetProject})
	if err != nil {
		return "", false, err
	}
	for _, candidate := range existing {
		if strings.ToLower(strings.TrimSpace(candidate.GetString("title"))) == key {
			return candidate.Id, false, nil
		}
	}

	col, err := app.FindCollectionByNameOrId("boards_epics")
	if err != nil {
		return "", false, err
	}
	made := core.NewRecord(col)
	made.Set("project", targetProject)
	made.Set("title", title)
	made.Set("color", source.GetString("color"))
	made.Set("position", source.GetString("position"))
	if err := app.Save(made); err != nil {
		return "", false, err
	}
	return made.Id, true, nil
}

// membersOnly keeps the ids that hold a membership on the project.
func membersOnly(app core.App, projectID string, userIDs []string) []string {
	out := []string{}
	for _, id := range userIDs {
		if id == "" {
			continue
		}
		n, err := app.CountRecords("boards_project_members", dbx.HashExp{"project": projectID, "user": id})
		if err == nil && n > 0 {
			out = append(out, id)
		}
	}
	return out
}

// handoffDescription moves the card's collaborative text — its description
// and each collaborative field of its type — between rooms.
//
// Source: the fragments linger until the room closes, and a flush would find
// them "changed" relative to no baseline and try to write them to a card that
// now belongs elsewhere (the flush refuses, loudly). Setting each baseline to
// the stored text keeps every later flush silent unless someone edits a stale
// fragment — and even then the refusal stands. Those baselines stay out of the
// source room's fingerprint, since its records no longer hold the card.
//
// Target: an open room was bootstrapped before this card existed there, so
// its fragments are seeded now and the update is published to every client in
// the room. A closed room needs nothing; bootstrap seeds from the record.
func handoffDescription(app core.App, rt *boardRealtime, source, target string, card *core.Record) {
	if rt == nil {
		return
	}
	seeds := cardSeeds(card, newFormCache(app))
	if rt.state != nil {
		for _, seed := range seeds {
			rt.state.setBaseline(source, seed.fragment, normalizedText(seed.format, seed.text))
		}
	}
	seedCardInOpenRoom(app, rt, target, card)
}

// seedCardInOpenRoom puts a card's text into its board's open document: the
// room was seeded before the card existed there (a move, or a card a rule
// made), so without this the editor shows it empty and the first keystroke
// replaces the stored text. A closed room needs nothing; bootstrap seeds it.
func seedCardInOpenRoom(app core.App, rt *boardRealtime, projectID string, card *core.Record) {
	if rt == nil || rt.runtime == nil {
		return
	}
	handle := rt.runtime.HandleFor(projectID)
	if handle == nil {
		return
	}
	seeds := cardSeeds(card, newFormCache(app))
	seeded := false
	for _, seed := range seeds {
		pm := fragmentPM(seed.format, seed.text)
		pmJSON, err := json.Marshal(pm)
		if err != nil {
			continue
		}
		err = handle.WithDoc(func(doc *yjsdoc.Doc) error {
			return yjsdoc.SeedFragmentFromPMJSON(doc, seed.fragment, pmJSON)
		})
		if err != nil {
			activityLog.Warn("could not seed a card's fragment into its open board", "card", card.Id, "fragment", seed.fragment, "error", err)
			continue
		}
		seeded = true
		if rt.state != nil {
			rt.state.setBaseline(projectID, seed.fragment, fragmentText(seed.format, pm))
		}
	}
	if !seeded {
		return
	}
	if room := rt.runtime.RoomFor(projectID); room != nil {
		if update, err := handle.EncodeStateAsUpdate(); err == nil {
			if err := room.PublishDocUpdate(update); err != nil {
				activityLog.Warn("could not publish a card's seeded fragments", "card", card.Id, "error", err)
			}
		}
	}
}
