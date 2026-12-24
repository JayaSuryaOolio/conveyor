package store

import (
	"database/sql"
	"fmt"
	"strings"
	"time"
)

// archiveLabelEvent marks a status move to archived made by the archived:* label.
const archiveLabelEvent = "archived_by_label"

// SetArchived moves the task to archived (on) or back to the status it had before its last move to
// archived (off), bypassing the transition table: the label is a human act on any status. The previous
// status is the "from" of the latest "-> archived" status_changed event, so it stays traceable.
// It reports whether the status changed. A task that was running comes back as todo (its run was ended).
func SetArchived(db *sql.DB, id int64, on bool) (bool, error) {
	changed := false
	err := inTx(db, func(tx *sql.Tx) error {
		var from Status
		if err := tx.QueryRow(`SELECT status FROM tasks WHERE id=?`, id).Scan(&from); err != nil {
			return fmt.Errorf("task %d: %w", id, err)
		}
		to := StatusArchived
		if !on {
			if from != StatusArchived {
				return nil
			}
			to = StatusBacklog
			var d string
			var evID int64
			err := tx.QueryRow(`SELECT id, detail FROM events WHERE task_id=? AND kind='status_changed' AND detail LIKE '% -> archived (%' ORDER BY id DESC LIMIT 1`, id).Scan(&evID, &d)
			if err != nil && err != sql.ErrNoRows {
				return fmt.Errorf("previous status: %w", err)
			}
			// Only undo what the label did: a task parked by hand (no marker after its archive event) stays.
			var n int
			if err := tx.QueryRow(`SELECT COUNT(*) FROM events WHERE task_id=? AND kind=? AND id>?`, id, archiveLabelEvent, evID).Scan(&n); err != nil {
				return fmt.Errorf("archive marker: %w", err)
			}
			if n == 0 {
				return nil
			}
			if prev, _, _ := strings.Cut(d, " -> "); Status(prev).Valid() && prev != "" && Status(prev) != StatusArchived {
				to = Status(prev)
			}
			if to == StatusRunning {
				to = StatusTodo
			}
		} else if from == StatusArchived {
			return nil
		}
		// Direct write on purpose: the label also archives sub-tasks and un-archives to the earlier status.
		res, err := tx.Exec(`UPDATE tasks SET status=?, updated_at=? WHERE id=? AND status=?`, to, now(), id, from)
		if err != nil {
			return fmt.Errorf("update status: %w", err)
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return fmt.Errorf("task %d changed concurrently (was %s)", id, from)
		}
		changed = true
		if err := recordEvent(tx, id, "status_changed", fmt.Sprintf(statusDetail, from, to, ActorHuman)); err != nil {
			return err
		}
		if on {
			return recordEvent(tx, id, archiveLabelEvent, "archived by "+LabelArchiveTree)
		}
		return nil
	})
	if changed {
		notifyTask(id)
		Wake(time.Time{}) // a restored todo or blocker
	}
	return changed, err
}
