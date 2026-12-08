package pipeline

import (
	"testing"

	"github.com/onelastcommit/noctra/internal/source"
)

func TestRepoSkip_HeldWhileRoutingIsUnchanged(t *testing.T) {
	p := &Pipeline{skipped: map[string]struct{}{}}
	ticket := source.Ticket{Identifier: "ENG-547"}

	p.skipForMissingRepo(ticket)

	if p.releaseRepoSkipLocked(ticket) {
		t.Fatal("a ticket whose routing has not changed should stay skipped")
	}
	if _, ok := p.skipped["ENG-547"]; !ok {
		t.Fatal("ENG-547 should still be in the skipped set")
	}
}

func TestRepoSkip_ReleasedWhenTheTicketGainsAProject(t *testing.T) {
	p := &Pipeline{skipped: map[string]struct{}{}}
	p.skipForMissingRepo(source.Ticket{Identifier: "ENG-547"})

	moved := source.Ticket{Identifier: "ENG-547", ProjectName: "Atomic Streaks", RepoRef: "onelastcommit/atomic-streaks", RepoBranch: "staging"}
	if !p.releaseRepoSkipLocked(moved) {
		t.Fatal("a ticket that gained a project should be released")
	}
	if _, ok := p.skipped["ENG-547"]; ok {
		t.Fatal("ENG-547 should no longer be skipped")
	}
	if _, ok := p.repoSkips["ENG-547"]; ok {
		t.Fatal("ENG-547 routing should be forgotten once released")
	}
}

func TestRepoSkip_ReleasedWhenTheDirectiveChanges(t *testing.T) {
	p := &Pipeline{skipped: map[string]struct{}{}}
	p.skipForMissingRepo(source.Ticket{Identifier: "ENG-1", ProjectName: "Site"})

	if !p.releaseRepoSkipLocked(source.Ticket{Identifier: "ENG-1", ProjectName: "Site", RepoRef: "owner/site"}) {
		t.Fatal("adding a Repo: directive to the same project should release the ticket")
	}
}

func TestRepoSkip_OtherSkipsAreLeftAlone(t *testing.T) {
	p := &Pipeline{skipped: map[string]struct{}{"ENG-302": {}}}

	if p.releaseRepoSkipLocked(source.Ticket{Identifier: "ENG-302", ProjectName: "Atomic Streaks"}) {
		t.Fatal("a skip for another reason, such as a login hold, must not be released by routing")
	}
	if _, ok := p.skipped["ENG-302"]; !ok {
		t.Fatal("ENG-302 should still be skipped")
	}
}

func TestResetRetries_ForgetsRepoRouting(t *testing.T) {
	p := &Pipeline{skipped: map[string]struct{}{}, failedAttempts: map[string]int{}}
	p.skipForMissingRepo(source.Ticket{Identifier: "ENG-9"})

	p.resetRetries("ENG-9")

	if _, ok := p.repoSkips["ENG-9"]; ok {
		t.Fatal("requeueing should forget the remembered routing")
	}
}
