// Package seed provides the system dictionary catalog.
package seed

import (
	"bytes"
	"embed"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"strings"
)

//go:embed categories.json fact_types.json skills/*.json
var source embed.FS

var keyPattern = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

type Entry struct {
	Key  string `json:"key"`
	Name string `json:"name"`
}

type Skill struct {
	Entry
	Category string  `json:"category"`
	Signals  []Entry `json:"signals,omitempty"`
}

type Catalog struct {
	Categories []Entry
	FactTypes  []Entry
	Skills     []Skill
}

// Load reads and validates the embedded catalog before it can be written to a database.
func Load() (Catalog, error) {
	var catalog Catalog
	if err := readJSON("categories.json", &catalog.Categories); err != nil {
		return Catalog{}, err
	}
	if err := readJSON("fact_types.json", &catalog.FactTypes); err != nil {
		return Catalog{}, err
	}
	if len(catalog.Categories) != 20 || len(catalog.FactTypes) != 24 {
		return Catalog{}, fmt.Errorf("expected 20 categories and 24 fact types")
	}

	categories := make(map[string]struct{})
	for _, entry := range catalog.Categories {
		if err := addEntry(categories, entry); err != nil {
			return Catalog{}, fmt.Errorf("categories: %w", err)
		}
	}
	factTypes := make(map[string]struct{})
	for _, entry := range catalog.FactTypes {
		if err := addEntry(factTypes, entry); err != nil {
			return Catalog{}, fmt.Errorf("fact types: %w", err)
		}
	}

	skillKeys := make(map[string]struct{})
	for _, track := range []struct {
		name string
		min  int
		max  int
	}{
		{"backend", 50, 100},
		{"qa", 40, 70},
		{"devops-sre", 40, 70},
		{"frontend-fullstack", 40, 70},
		{"analytics", 40, 70},
		{"engineering-core", 1, 0},
	} {
		var skills []Skill
		if err := readJSON("skills/"+track.name+".json", &skills); err != nil {
			return Catalog{}, err
		}
		if len(skills) < track.min || (track.max != 0 && len(skills) > track.max) {
			return Catalog{}, fmt.Errorf("track %s has an invalid skill count: %d", track.name, len(skills))
		}
		for _, skill := range skills {
			if err := addEntry(skillKeys, skill.Entry); err != nil {
				return Catalog{}, fmt.Errorf("track %s: %w", track.name, err)
			}
			if _, exists := categories[skill.Category]; !exists {
				return Catalog{}, fmt.Errorf("skill %q refers to unknown category %q", skill.Key, skill.Category)
			}
			signalKeys := make(map[string]struct{})
			for _, signal := range skill.Signals {
				if err := addEntry(signalKeys, signal); err != nil {
					return Catalog{}, fmt.Errorf("signals for skill %q: %w", skill.Key, err)
				}
			}
		}
		catalog.Skills = append(catalog.Skills, skills...)
	}
	return catalog, nil
}

func addEntry(keys map[string]struct{}, entry Entry) error {
	if !keyPattern.MatchString(entry.Key) || strings.TrimSpace(entry.Name) == "" {
		return fmt.Errorf("invalid key or empty name for %q", entry.Key)
	}
	if _, exists := keys[entry.Key]; exists {
		return fmt.Errorf("duplicate key %q", entry.Key)
	}
	keys[entry.Key] = struct{}{}
	return nil
}

func readJSON(path string, dest any) error {
	data, err := source.ReadFile(path)
	if err != nil {
		return err
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dest); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return fmt.Errorf("%s: expected exactly one JSON value", path)
	}
	return nil
}
