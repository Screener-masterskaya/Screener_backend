package evidence

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The whole state machine of lifecycle § 1: every status against every action.
func TestNext(t *testing.T) {
	allowed := map[Status]map[Action]Status{
		StatusSuggested: {ActionAccept: StatusAccepted, ActionEdit: StatusEdited, ActionReject: StatusRejected},
		StatusAccepted:  {ActionEdit: StatusEdited, ActionWithdraw: StatusRejected},
		StatusEdited:    {ActionEdit: StatusEdited, ActionWithdraw: StatusRejected},
		StatusRejected:  {}, // terminal
	}
	actions := []Action{ActionAccept, ActionEdit, ActionReject, ActionWithdraw}

	for from, ok := range allowed {
		for _, action := range actions {
			t.Run(string(from)+"/"+string(action), func(t *testing.T) {
				to, err := Next(from, action)
				if want, isAllowed := ok[action]; isAllowed {
					require.NoError(t, err)
					assert.Equal(t, want, to)
				} else {
					require.ErrorIs(t, err, ErrTransition)
				}
			})
		}
	}
}

func TestDeletable(t *testing.T) {
	assert.True(t, StatusSuggested.Deletable(), "an untouched suggestion may be removed")
	assert.False(t, StatusAccepted.Deletable())
	assert.False(t, StatusEdited.Deletable())
	assert.False(t, StatusRejected.Deletable(), "a rejected fact keeps its history")
}

func TestUsableForAssessment(t *testing.T) {
	assert.False(t, StatusSuggested.UsableForAssessment(), "a suggested fact must not justify an assessment")
	assert.True(t, StatusAccepted.UsableForAssessment())
	assert.True(t, StatusEdited.UsableForAssessment())
	assert.False(t, StatusRejected.UsableForAssessment())
}

func ptr[T any](v T) *T { return &v }

func validNew() NewEvidence {
	return NewEvidence{
		Fields: Fields{
			Title:      "Спроектировал outbox для billing",
			FactTypeID: uuid.New(),
			PeriodFrom: time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC),
			PeriodTo:   time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC),
		},
		Links: []LinkInput{{SkillID: ptr(uuid.New()), Reason: "Проектирование межсервисного взаимодействия"}},
	}
}

func TestValidateManual(t *testing.T) {
	tests := []struct {
		name    string
		change  func(*NewEvidence)
		wantErr string
	}{
		{name: "valid"},
		{name: "empty title", change: func(n *NewEvidence) { n.Title = "  " }, wantErr: "title is required"},
		{name: "no fact type", change: func(n *NewEvidence) { n.FactTypeID = uuid.Nil }, wantErr: "fact_type_id is required"},
		{name: "no period", change: func(n *NewEvidence) { n.PeriodFrom = time.Time{} }, wantErr: "period_from and period_to are required"},
		{name: "period backwards", change: func(n *NewEvidence) { n.PeriodTo = n.PeriodFrom.AddDate(0, 0, -1) }, wantErr: "must not be after"},
		{name: "unknown source", change: func(n *NewEvidence) { n.Source = "telegram" }, wantErr: `unknown source "telegram"`},
		{name: "empty external id", change: func(n *NewEvidence) { n.ExternalID = ptr("") }, wantErr: "external_id must not be empty"},
		{name: "external id without source", change: func(n *NewEvidence) { n.ExternalID = ptr("pr-123") }, wantErr: "must look like <source>:<id>"},
		{name: "external id of another source", change: func(n *NewEvidence) { n.Source, n.ExternalID = "jira", ptr("github:org/repo:pr:1") }, wantErr: `prefix "github" must match source "jira"`},
		{name: "manual external id", change: func(n *NewEvidence) { n.ExternalID = ptr("manual:note-1") }},
		{name: "empty source url", change: func(n *NewEvidence) { n.SourceURL = ptr(" ") }, wantErr: "source_url must be an absolute http or https URL"},
		{name: "javascript source url", change: func(n *NewEvidence) { n.SourceURL = ptr("javascript:alert(1)") }, wantErr: "source_url must be an absolute http or https URL"},
		{name: "relative source url", change: func(n *NewEvidence) { n.SourceURL = ptr("/pr/1") }, wantErr: "source_url must be an absolute http or https URL"},
		{name: "https source url", change: func(n *NewEvidence) { n.SourceURL = ptr("https://github.com/org/repo/pull/1") }},
		{name: "override revision below 1", change: func(n *NewEvidence) {
			n.Links[0] = LinkInput{RequirementID: ptr(uuid.New()), TrackID: ptr(uuid.New()), OverrideID: ptr(uuid.New()), OverrideRevision: ptr(0), Reason: "r"}
		}, wantErr: "override_revision must be at least 1"},
		{name: "no links", change: func(n *NewEvidence) { n.Links = nil }, wantErr: "at least one link"},
		{name: "link without target", change: func(n *NewEvidence) { n.Links[0].SkillID = nil }, wantErr: "links[0]: a skill or a requirement is required"},
		{name: "requirement without track", change: func(n *NewEvidence) { n.Links[0].RequirementID = ptr(uuid.New()) }, wantErr: "track_id is required"},
		{name: "track without requirement", change: func(n *NewEvidence) { n.Links[0].TrackID = ptr(uuid.New()) }, wantErr: "track_id is only allowed"},
		{name: "link without reason", change: func(n *NewEvidence) { n.Links[0].Reason = "" }, wantErr: "reason is required"},
		{name: "manual link with confidence", change: func(n *NewEvidence) { n.Links[0].Confidence = ptr(0.9) }, wantErr: "confidence is set only by an agent"},
		{name: "override id without revision", change: func(n *NewEvidence) {
			n.Links[0] = LinkInput{RequirementID: ptr(uuid.New()), TrackID: ptr(uuid.New()), OverrideID: ptr(uuid.New()), Reason: "r"}
		}, wantErr: "override_id and override_revision go together"},
		{name: "override on a skill link", change: func(n *NewEvidence) {
			n.Links[0].OverrideID, n.Links[0].OverrideRevision = ptr(uuid.New()), ptr(1)
		}, wantErr: "override is only allowed with requirement_id"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			n := validNew()
			if tt.change != nil {
				tt.change(&n)
			}

			err := n.validateManual()
			if tt.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorIs(t, err, ErrInvalid)
			assert.Contains(t, err.Error(), tt.wantErr)
		})
	}
}

func TestDiffFields(t *testing.T) {
	old := validNew().Fields
	changed := old
	changed.Title = "Новое название"
	changed.PeriodTo = old.PeriodTo.AddDate(0, 0, -1)

	diff := diffFields(old, changed)
	assert.Equal(t, change{From: old.Title, To: "Новое название"}, diff["title"])
	assert.Equal(t, change{From: "2026-12-31", To: "2026-12-30"}, diff["period_to"])
	assert.Len(t, diff, 2)
	assert.Empty(t, diffFields(old, old))
}
