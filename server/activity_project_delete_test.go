package boards

import (
	"context"
	"log/slog"
	"strings"
	"sync"
	"testing"
)

// Deleting a board deletes its cards, and deleting a parent card first clears
// `parent` on its sub-tasks. That update's history row is written after the
// transaction commits, when the sub-task and the board are already gone; a
// card that no longer exists has no history to write (TINYCLD-4W).
func TestCardActivity_DeletingABoardWithSubtasksWritesNoFailedHistory(t *testing.T) {
	env := setupActivityEnv(t)
	registerCardParentGuard(env.app)
	registerCardParentRollup(env.app)
	child := cardsCard(t, env.app, env.project, env.list, "child", "a1", env.owner)
	fresh, err := env.app.FindRecordById("boards_cards", child.Id)
	if err != nil {
		t.Fatal(err)
	}
	fresh.Set("parent", env.card.Id)
	if err := env.app.Save(fresh); err != nil {
		t.Fatalf("parent: %v", err)
	}

	rec := &activityLogRecorder{}
	prev := slog.Default()
	slog.SetDefault(slog.New(rec))
	t.Cleanup(func() { slog.SetDefault(prev) })

	project, err := env.app.FindRecordById("boards_projects", env.project.Id)
	if err != nil {
		t.Fatal(err)
	}
	if err := env.app.Delete(project); err != nil {
		t.Fatalf("delete the board: %v", err)
	}

	if failed := rec.matching("activity write failed"); len(failed) > 0 {
		t.Fatalf("deleting the board logged %d failed history writes", len(failed))
	}
}

type activityLogRecorder struct {
	mu   sync.Mutex
	msgs []string
}

func (r *activityLogRecorder) Enabled(context.Context, slog.Level) bool { return true }
func (r *activityLogRecorder) WithAttrs([]slog.Attr) slog.Handler       { return r }
func (r *activityLogRecorder) WithGroup(string) slog.Handler            { return r }

func (r *activityLogRecorder) Handle(_ context.Context, rec slog.Record) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.msgs = append(r.msgs, rec.Message)
	return nil
}

func (r *activityLogRecorder) matching(substr string) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []string
	for _, m := range r.msgs {
		if strings.Contains(m, substr) {
			out = append(out, m)
		}
	}
	return out
}
