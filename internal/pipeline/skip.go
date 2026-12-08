package pipeline

import (
	"strings"

	"github.com/onelastcommit/noctra/internal/source"
)

func ticketFingerprint(t source.Ticket) string {
	return strings.Join([]string{t.Title, t.Description, t.ProjectName, t.RepoRef, t.RepoBranch}, "\x00")
}

func (p *Pipeline) releaseSkipIfEditedLocked(t source.Ticket) bool {
	fingerprint, ok := p.skipped[t.Identifier]
	if !ok || fingerprint == ticketFingerprint(t) {
		return false
	}
	delete(p.skipped, t.Identifier)
	return true
}
