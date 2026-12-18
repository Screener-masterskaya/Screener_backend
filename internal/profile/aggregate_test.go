package profile

import (
	"testing"

	"github.com/google/uuid"
)

func TestAggregatePartialReport(t *testing.T) {
	zero, three := 0, 3
	sqlID, goID := uuid.New(), uuid.New()
	groups := []Group{
		{ID: sqlID, Name: "SQL", Requirements: []Requirement{
			{LevelOrder: 1, Score: &zero},
			{LevelOrder: 2, Score: &three},
			{LevelOrder: 6},
		}},
		{ID: goID, Name: "Go", Requirements: []Requirement{{LevelOrder: 8}}},
	}
	got := Aggregate(8, groups)
	want := []GroupResult{
		{ID: sqlID, Name: "SQL", Current: 1.5, Target: 3},
		{ID: goID, Name: "Go", Current: 0, Target: 8},
	}
	if got.MaxLevel != 8 || len(got.Groups) != len(want) {
		t.Fatalf("unexpected profile: %+v", got)
	}
	for i := range want {
		if got.Groups[i] != want[i] {
			t.Errorf("group %d: got %+v, want %+v", i, got.Groups[i], want[i])
		}
	}
}

func TestAggregateEmptyReport(t *testing.T) {
	for _, levels := range []int{5, 8} {
		got := Aggregate(levels, []Group{
			{Name: "SQL", Requirements: []Requirement{{LevelOrder: levels}}},
			{Name: "Go"},
		})
		if got.MaxLevel != levels || len(got.Groups) != 2 {
			t.Fatalf("scale %d: unexpected profile %+v", levels, got)
		}
		if sql := got.Groups[0]; sql.Current != 0 || sql.Target != float64(levels) {
			t.Errorf("scale %d: unexpected SQL result %+v", levels, sql)
		}
		if empty := got.Groups[1]; empty.Current != 0 || empty.Target != 0 {
			t.Errorf("empty group: %+v", empty)
		}
	}
}
