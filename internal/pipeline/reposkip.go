package pipeline

import "github.com/onelastcommit/noctra/internal/source"

func repoRouting(t source.Ticket) string {
	return t.ProjectName + "\x00" + t.RepoRef + "\x00" + t.RepoBranch
}

func (p *Pipeline) skipForMissingRepo(t source.Ticket) {
	p.mu.Lock()
	if p.repoSkips == nil {
		p.repoSkips = map[string]string{}
	}
	p.repoSkips[t.Identifier] = repoRouting(t)
	p.mu.Unlock()
	p.skipPermanently(t.Identifier)
}

func (p *Pipeline) releaseRepoSkipLocked(t source.Ticket) bool {
	routing, ok := p.repoSkips[t.Identifier]
	if !ok || routing == repoRouting(t) {
		return false
	}
	delete(p.repoSkips, t.Identifier)
	delete(p.skipped, t.Identifier)
	return true
}
