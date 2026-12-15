package pipeline

import (
	"testing"

	"github.com/onelastcommit/noctra/internal/source"
)

func skippedTicket() source.Ticket {
	return source.Ticket{Identifier: "ENG-547", Title: "Pause 1/3", Description: "The pause record"}
}

func TestSkip_HeldWhileTheTicketIsUnchanged(t *testing.T) {
	p := &Pipeline{skipped: map[string]string{}}
	p.skipPermanently(skippedTicket())

	if p.releaseSkipIfEditedLocked(skippedTicket()) {
		t.Fatal("an unchanged ticket should stay skipped")
	}
	if _, ok := p.skipped["ENG-547"]; !ok {
		t.Fatal("ENG-547 should still be skipped")
	}
}

func TestSkip_ReleasedWhenTheTicketIsEdited(t *testing.T) {
	edits := map[string]func(*source.Ticket){
		"project added":     func(t *source.Ticket) { t.ProjectName = "Atomic Streaks" },
		"repo directive":    func(t *source.Ticket) { t.RepoRef = "onelastcommit/atomic-streaks" },
		"branch directive":  func(t *source.Ticket) { t.RepoBranch = "staging" },
		"title reworded":    func(t *source.Ticket) { t.Title = "Pause 1/3: the record" },
		"description added": func(t *source.Ticket) { t.Description += "\nMore detail" },
	}
	for name, edit := range edits {
		t.Run(name, func(t *testing.T) {
			p := &Pipeline{skipped: map[string]string{}}
			p.skipPermanently(skippedTicket())

			edited := skippedTicket()
			edit(&edited)
			if !p.releaseSkipIfEditedLocked(edited) {
				t.Fatal("an edited ticket should be released")
			}
			if _, ok := p.skipped["ENG-547"]; ok {
				t.Fatal("ENG-547 should no longer be skipped")
			}
		})
	}
}

func TestSkip_NewCommentsAndStateDoNotRelease(t *testing.T) {
	p := &Pipeline{skipped: map[string]string{}}
	p.skipPermanently(skippedTicket())

	seen := skippedTicket()
	seen.State = "Next"
	seen.Comments = []source.Comment{{Body: "❌ Noctra: No repo for this ticket"}}
	seen.Labels = []source.Label{{Name: "noctra"}}
	if p.releaseSkipIfEditedLocked(seen) {
		t.Fatal("Noctra's own comments and state moves must not release a skip")
	}
}

func TestSkip_UnskippedTicketIsNotReleased(t *testing.T) {
	p := &Pipeline{skipped: map[string]string{}}

	if p.releaseSkipIfEditedLocked(skippedTicket()) {
		t.Fatal("a ticket that was never skipped has nothing to release")
	}
}
