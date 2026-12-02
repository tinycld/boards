package boards

import (
	"context"
	"sync"
	"time"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"ganigeorgiev.com/pocketbase/pocketbase/tools/types"
	"github.com/pocketbase/dbx"

	"tinycld.org/core/notify"
	"tinycld.org/core/readonly"
)

// Due-date notices: "due soon" and "overdue", once each per due date.
//
// A minute ticker (calendar's reminders.go shape) sweeps for cards whose
// due date has crossed a boundary and whose stamp for that boundary is still
// empty, notifies the card's watchers and assignees, and stamps the card. The
// stamps are columns rather than an in-memory map so "once" survives a
// restart or a redeploy — the failure calendar's map has by design.
//
// Boundaries are DAY-granular, matching lib/due-state.ts: a card is "soon"
// from the start of the day two days before it is due (today plus the next
// two days), and "overdue" from the start of the day after. `due` is stored
// as the day at midnight UTC (the picker writes YYYY-MM-DD), so the
// comparisons are on that frame. Time zone is the server's, as the calendar
// reminders are.
//
// A card whose deadline names a TIME (`due_has_time`) is overdue from that
// instant, not from the next morning — the one place the instant frame is
// the right one. "Soon" stays on the day frame for both.
//
// A card sitting in a done or canceled list, or archived, gets no notice:
// finished work is not late, whichever way it finished. A backlog card still
// does — a due date on it is an explicit ask, not a scheduling accident.

const notifyTypeDue = "boards_due"

const soonWindowDays = 2

// schedulerWrites marks the ticker's own stamping saves so the update hook
// below leaves them alone — every OTHER update restores the stored stamps.
var schedulerWrites sync.Map // *core.Record → struct{}

func registerDueNotices(app core.App) {
	app.OnRecordUpdate("boards_cards").BindFunc(func(e *core.RecordEvent) error {
		if _, mine := schedulerWrites.Load(e.Record); mine {
			return e.Next()
		}
		original := e.Record.Original()
		if original.GetString("project") == "" {
			return e.Next()
		}
		if original.GetString("due") != e.Record.GetString("due") ||
			original.GetBool("due_has_time") != e.Record.GetBool("due_has_time") {
			// A new due date — or the same day given a time — is a new
			// deadline: both notices fire again.
			e.Record.Set("due_soon_notified_at", "")
			e.Record.Set("overdue_notified_at", "")
		} else {
			e.Record.Set("due_soon_notified_at", original.GetDateTime("due_soon_notified_at"))
			e.Record.Set("overdue_notified_at", original.GetDateTime("overdue_notified_at"))
		}
		return e.Next()
	})
}

// dueNoticeInterval is the due-notice sweep's cadence.
const dueNoticeInterval = 60 * time.Second

// sweepEvery runs sweep at once and then every interval, until ctx ends (the
// app's terminate). The sweeps run as background jobs, which the terminate
// waits for, so a sweep never queries a closed database.
//
// A tick that falls while the server is read-only is skipped, not queued: a
// sweep writes without a request, so the middleware cannot refuse it. The
// next tick after the mode ends does the skipped work, because every sweep
// reads what is due from the database (stamps, list_changed_at, sprint
// dates), not from the tick. This is the rule core's cron guard keeps for
// app.Cron() jobs.
func sweepEvery(ctx context.Context, app core.App, name string, interval time.Duration, sweep func(now time.Time)) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	tick := func() {
		if readonly.Active(app) {
			activityLog.Debug("sweep tick skipped: read-only", "sweep", name)
			return
		}
		sweep(time.Now())
	}
	tick()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			tick()
		}
	}
}

// sweepInterrupted reports that read-only mode started after a sweep's tick
// began. Each sweep checks it before each unit of work and stops, so it does
// not keep writing into the pause; what it did not reach is still due at the
// next tick after the mode ends. The check and the write are not atomic, so
// a write already started finishes.
func sweepInterrupted(app core.App) bool {
	return readonly.Active(app)
}

const pbDateFormat = "2006-01-02 15:04:05.000Z"

// checkDueNotices runs one sweep as of `now`. Exposed with the clock as a
// parameter so the tests can place a card on either side of a boundary.
func checkDueNotices(app core.App, now time.Time) {
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	soonUntil := today.AddDate(0, 0, soonWindowDays+1) // exclusive: due < this is "soon"

	rows, err := app.FindRecordsByFilter(
		"boards_cards",
		"due != '' && archived = false && ("+
			"(due_soon_notified_at = '' && due < {:soon}) || "+
			"(overdue_notified_at = '' && ("+
			"(due_has_time = false && due < {:today}) || "+
			"(due_has_time = true && due < {:now}))))",
		"", 0, 0,
		dbx.Params{
			"soon":  soonUntil.Format(pbDateFormat),
			"today": today.Format(pbDateFormat),
			"now":   now.UTC().Format(pbDateFormat),
		},
	)
	if err != nil {
		activityLog.Warn("due notice sweep failed", "error", err)
		return
	}

	for _, card := range rows {
		if sweepInterrupted(app) {
			return
		}
		if cardInClosedList(app, card) {
			continue
		}
		due := card.GetDateTime("due").Time()
		isOverdue := due.Before(today)
		if card.GetBool("due_has_time") {
			isOverdue = due.Before(now)
		}
		changed := false
		if isOverdue && card.GetDateTime("overdue_notified_at").IsZero() {
			notifyDue(app, card, "overdue", "A card you follow is overdue")
			card.Set("overdue_notified_at", types.NowDateTime())
			changed = true
		}
		if card.GetDateTime("due_soon_notified_at").IsZero() {
			// A card that is already overdue when first seen gets the overdue
			// notice only; "due soon" would be stale news.
			if !isOverdue {
				notifyDue(app, card, "soon", "A card you follow is due soon")
			}
			card.Set("due_soon_notified_at", types.NowDateTime())
			changed = true
		}
		if !changed {
			continue
		}
		schedulerWrites.Store(card, struct{}{})
		if err := app.Save(card); err != nil {
			activityLog.Warn("due notice stamp failed", "card", card.Id, "error", err)
		}
		schedulerWrites.Delete(card)
	}
}

// notifyDue tells watchers and assignees, once each.
func notifyDue(app core.App, card *core.Record, event, headline string) {
	told := map[string]bool{}
	recipients := append(watcherIDs(app, card.Id), card.GetStringSlice("assignees")...)
	for _, userID := range recipients {
		if userID == "" || told[userID] {
			continue
		}
		told[userID] = true
		notify.NotifyUser(app, notify.NotifyParams{
			UserID:  userID,
			Type:    notifyTypeDue,
			Package: "boards",
			Title:   headline,
			Body:    truncateRunes(card.GetString("title"), 200),
			URL:     cardURL(app, card.Id),
			Meta: map[string]any{
				"targetCollection": "boards_cards",
				"targetRecord":     card.Id,
				"project":          card.GetString("project"),
				"event":            event,
			},
		})
	}
}
