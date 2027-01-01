package pipeline

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/onelastcommit/noctra/internal/config"
	"github.com/onelastcommit/noctra/internal/source"
	"github.com/onelastcommit/noctra/internal/state"
)

type commentSource struct {
	fetchSource
	err error
}

func (s commentSource) Comment(context.Context, source.Ticket, string) error { return s.err }

func TestPublishPlan(t *testing.T) {
	cases := []struct {
		name       string
		commentErr error
		pending    bool
	}{
		{"posted", nil, true},
		{"comment failed", errors.New("boom"), false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src := commentSource{fetchSource: fetchSource{name: "linear"}, err: tc.commentErr}
			p := &Pipeline{store: testStore(t), sources: []source.TicketSource{src}}
			if err := p.publishPlan(context.Background(), progressTicket, "the plan"); !errors.Is(err, tc.commentErr) {
				t.Errorf("err = %v; want %v", err, tc.commentErr)
			}
			if got := p.hasPendingPlan(progressTicket.Identifier); got != tc.pending {
				t.Errorf("hasPendingPlan = %v; want %v", got, tc.pending)
			}
		})
	}
}

func TestCheckPlanApproval_Jira(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/rest/api/3/issue/PROJ-7/comment", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"comments":[` + jiraComment(source.PlanConfirmCommentPrefix) + `,` + jiraComment("lgtm") + `]}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	p := &Pipeline{sources: []source.TicketSource{source.NewJira(source.JiraConfig{BaseURL: srv.URL})}}
	approved, err := p.checkPlanApproval(context.Background(), "PROJ-7", state.PlanState{Source: "jira", IssueID: "10007"})
	if err != nil {
		t.Fatal(err)
	}
	if !approved {
		t.Error("approved = false; want true")
	}
}

func jiraComment(text string) string {
	return `{"body":{"type":"doc","version":1,"content":[{"type":"paragraph","content":[{"type":"text","text":"` + text + `"}]}]}}`
}

func TestPollOnce_MaxRetriesDuringFailures(t *testing.T) {
	tickets := make([]source.Ticket, 200)
	for i := range tickets {
		tickets[i] = progressTicket
	}
	p := &Pipeline{
		cfg:            &config.Config{MaxConcurrent: 1, MaxRetries: 1},
		sources:        []source.TicketSource{fetchSource{name: "linear", tickets: tickets}},
		active:         map[string]struct{}{},
		failedAttempts: map[string]int{progressTicket.Identifier: 1},
	}

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for range 200 {
			p.bumpFailed("ENG-2")
		}
	}()
	p.pollOnce(context.Background(), &wg)
	wg.Wait()

	if len(p.active) != 0 {
		t.Errorf("active = %v; want none", p.active)
	}
}
