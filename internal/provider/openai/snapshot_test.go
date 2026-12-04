package openai

import "testing"

func TestResolveSnapshotModel(t *testing.T) {
	costMap := map[string]map[string]float64{
		"prompt": {
			"gpt-image-2":       0.005,
			"gpt-4o":            0.0025,
			"gpt-4o-2024-05-13": 0.005,
		},
	}

	cases := map[string]string{
		"gpt-image-2-2026-04-21": "gpt-image-2",
		"gpt-4o-2024-05-13":      "gpt-4o-2024-05-13", // explicit snapshot price wins
		"gpt-4o-2024-08-06":      "gpt-4o",
		"gpt-image-2":            "gpt-image-2",
		"unknown-2026-01-01":     "unknown-2026-01-01",
		"ft:gpt-4o:org::id":      "ft:gpt-4o:org::id",
	}

	for in, want := range cases {
		if got := ResolveSnapshotModel(costMap, in); got != want {
			t.Errorf("ResolveSnapshotModel(%q) = %q, want %q", in, got, want)
		}
	}
}
