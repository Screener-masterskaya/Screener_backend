package readiness

import (
	"encoding/json"
	"math"
	"os"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPolicyExamples(t *testing.T) {
	type expectedGap struct {
		ID     string
		Reason GapReason
		Blocks bool
	}
	var cases []struct {
		Name          string
		Source        string
		Groups        []Group
		Percent       *float64
		Status        Status
		Gaps          []expectedGap
		CriticalNA    []string   `json:"critical_na"`
		GroupPercents []*float64 `json:"group_percents"`
	}
	data, err := os.ReadFile("testdata/policy_examples.json")
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(data, &cases))
	require.NotEmpty(t, cases)

	policy, err := NewWeighted(DefaultThreshold)
	require.NoError(t, err)
	for _, tc := range cases {
		t.Run(tc.Name, func(t *testing.T) {
			t.Log(tc.Source)
			got, err := policy.Evaluate(Input{Groups: tc.Groups})
			require.NoError(t, err)
			requirePercent(t, tc.Percent, got.Percent)
			require.Equal(t, tc.Status, got.Status)
			require.Len(t, got.Groups, len(tc.GroupPercents))
			for i, percent := range tc.GroupPercents {
				requirePercent(t, percent, got.Groups[i].Percent)
			}
			require.Len(t, got.Gaps, len(tc.Gaps))
			for i, gap := range tc.Gaps {
				require.Equal(t, gap, expectedGap{got.Gaps[i].RequirementID, got.Gaps[i].Reason, got.Gaps[i].BlocksReady})
			}
			require.Len(t, got.CriticalNotApplicable, len(tc.CriticalNA))
			for i, id := range tc.CriticalNA {
				require.Equal(t, id, got.CriticalNotApplicable[i].RequirementID)
				require.NotEmpty(t, got.CriticalNotApplicable[i].Reason)
			}
		})
	}
}

func requirePercent(t *testing.T, want, got *float64) {
	t.Helper()
	if want == nil {
		require.Nil(t, got)
		return
	}
	require.NotNil(t, got)
	require.InDelta(t, *want, *got, 1e-9)
}

func TestInvalidReadinessInput(t *testing.T) {
	policy, err := NewWeighted(DefaultThreshold)
	require.NoError(t, err)
	for _, req := range []Requirement{
		{ID: "§ 9.10", Weight: 1.5, State: StateAssessed, Fulfilment: 1},
		{ID: "invalid-score", Weight: 1, State: StateAssessed, Fulfilment: math.NaN()},
		{ID: "missing-reason", Weight: 1, State: StateNotApplicable, NAReason: " \t "},
		{ID: "unknown-state", Weight: 1, State: "unknown"},
	} {
		_, err := policy.Evaluate(Input{Groups: []Group{{Weight: 1, Skills: []Skill{{Inactive: true, Weight: 1, Requirements: []Requirement{req}}}}}})
		require.ErrorIs(t, err, ErrInvalidInput, req.ID)
	}
	_, err = NewWeighted(math.NaN())
	require.ErrorIs(t, err, ErrInvalidInput)
}

func TestFulfilment(t *testing.T) {
	for score, want := range []float64{0, 1.0 / 3, 2.0 / 3, 1, 1} {
		got, err := Fulfilment(score, DefaultPassingScore)
		require.NoError(t, err)
		require.InDelta(t, want, got, 1e-9)
	}
	_, err := Fulfilment(5, 3)
	require.ErrorIs(t, err, ErrInvalidInput)
	_, err = Fulfilment(1, 0)
	require.ErrorIs(t, err, ErrInvalidInput)
}
