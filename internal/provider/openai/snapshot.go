package openai

import "regexp"

// snapshotDateSuffix matches dated snapshot suffixes like "-2026-04-21".
var snapshotDateSuffix = regexp.MustCompile(`-\d{4}-\d{2}-\d{2}$`)

// StripSnapshotDate turns a dated snapshot name (e.g. "gpt-image-2-2026-04-21")
// into its base model name ("gpt-image-2"). Other names are returned as is.
func StripSnapshotDate(model string) string {
	return snapshotDateSuffix.ReplaceAllString(model, "")
}

// ResolveSnapshotModel returns model if it is known by the provided cost map.
// Otherwise, if model is a dated snapshot whose base model is known, the base
// model is returned, so snapshots are priced as their base model unless the
// cost map lists them explicitly.
func ResolveSnapshotModel(costMap map[string]map[string]float64, model string) string {
	if hasModel(costMap, model) {
		return model
	}

	base := StripSnapshotDate(model)
	if base != model && hasModel(costMap, base) {
		return base
	}

	return model
}

func hasModel(costMap map[string]map[string]float64, model string) bool {
	for _, m := range costMap {
		if _, ok := m[model]; ok {
			return true
		}
	}

	return false
}

func (ce *CostEstimator) resolveModel(model string) string {
	return ResolveSnapshotModel(ce.tokenCostMap, model)
}
