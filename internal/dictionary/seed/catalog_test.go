package seed

import "testing"

func TestLoad(t *testing.T) {
	catalog, err := Load()
	if err != nil {
		t.Fatal(err)
	}

	for _, skill := range catalog.Skills {
		if skill.Key != "system-design" {
			continue
		}
		required := map[string]bool{
			"service-architecture": false,
			"adr":                  false,
			"technology-selection": false,
			"trade-off-analysis":   false,
			"migration-design":     false,
			"api-design":           false,
			"architecture-review":  false,
		}
		for _, signal := range skill.Signals {
			if _, exists := required[signal.Key]; exists {
				required[signal.Key] = true
			}
		}
		for key, found := range required {
			if !found {
				t.Errorf("system-design is missing signal %q", key)
			}
		}
		return
	}
	t.Fatal("catalog is missing system-design")
}
