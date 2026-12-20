package profile

import (
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/Screener-masterskaya/Screener_backend/internal/assessment"
)

func TestFromReport(t *testing.T) {
	first, second := uuid.New(), uuid.New()
	low, high := uuid.New(), uuid.New()
	zero, two := 0, 2
	report := assessment.Report{
		MaxLevel: 2,
		Levels: []assessment.Level{
			{ID: high, Score: 2},
			{ID: low, Score: 1},
		},
		Items: []assessment.Item{
			{GroupID: first, GroupName: "SQL", LevelID: low, Answer: assessment.Answer{Score: &zero}},
			{GroupID: second, GroupName: "Go", LevelID: high},
			{GroupID: first, GroupName: "SQL", LevelID: high, Answer: assessment.Answer{Score: &two}},
			{GroupID: first, GroupName: "SQL", LevelID: high},
		},
	}
	got, err := FromReport(report)
	if err != nil {
		t.Fatal(err)
	}
	want := []GroupResult{
		{ID: first, Name: "SQL", Current: 1, Target: 5.0 / 3},
		{ID: second, Name: "Go", Current: 0, Target: 2},
	}
	if got.MaxLevel != 2 || !slices.Equal(got.Groups, want) {
		t.Fatalf("got %+v, want scale 2 and groups %+v", got, want)
	}
}

func TestFromReportUnknownLevel(t *testing.T) {
	_, err := FromReport(assessment.Report{
		MaxLevel: 1,
		Levels:   []assessment.Level{{ID: uuid.New(), Score: 1}},
		Items:    []assessment.Item{{LevelID: uuid.New()}},
	})
	if err == nil {
		t.Fatal("expected an error for a level outside the report")
	}
}
