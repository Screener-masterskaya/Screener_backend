// Package seed provides the system matrix templates of the library (#34).
//
// Templates live in matrices/*.json and are embedded into the binary. Load validates
// them before anything is written, Apply publishes them to the database.
// The file format is described in README.md.
package seed

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"regexp"
)

//go:embed matrices/*.json
var source embed.FS

const (
	minLevels       = 4
	maxLevels       = 5
	minRequirements = 1
	maxRequirements = 3

	defaultWeight   = 1.0
	defaultRequired = true
	defaultCritical = false
)

var keyPattern = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// Matrix is a system matrix template with the version to publish.
type Matrix struct {
	Key         string
	Version     int
	Name        string
	Description string
	Levels      []Level // in matrix order
	Groups      []Group // in UI order
	Skills      []Skill // in file order
}

// Level is a level of the matrix, such as e1.
type Level struct {
	Key         string `json:"key"`
	Name        string `json:"name"`
	Description string `json:"description"`
}

// Group is a competency group.
type Group struct {
	Key    string
	Name   string
	Weight float64
}

// Skill links a dictionary skill to a group of the matrix.
type Skill struct {
	SkillKey string // system Skill.key from the dictionary
	Group    string // Group.Key
	Weight   float64
	// Requirements by level key, 1-3 per level, in file order.
	Requirements map[string][]Requirement
}

// Requirement is one LevelRequirement of a skill on a level.
type Requirement struct {
	Description string
	Weight      float64
	Required    bool
	Critical    bool
}

// Load reads and validates all embedded templates.
func Load() ([]Matrix, error) {
	return load(source)
}

func load(fsys fs.FS) ([]Matrix, error) {
	names, err := fs.Glob(fsys, "matrices/*.json")
	if err != nil {
		return nil, fmt.Errorf("list matrices: %w", err)
	}
	if len(names) == 0 {
		return nil, errors.New("no matrix templates found")
	}

	matrices := make([]Matrix, 0, len(names))
	seen := make(map[string]string, len(names))
	var errs []error

	for _, name := range names {
		data, err := fs.ReadFile(fsys, name)
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", name, err)
		}

		m, err := Parse(data)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", path.Base(name), err))
			continue
		}

		if other, ok := seen[m.Key]; ok {
			errs = append(errs, fmt.Errorf("%s: matrix key %q is already used in %s", path.Base(name), m.Key, other))
			continue
		}
		seen[m.Key] = path.Base(name)
		matrices = append(matrices, m)
	}

	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return matrices, nil
}

// Parse decodes one template strictly and validates it.
func Parse(data []byte) (Matrix, error) {
	var raw rawMatrix
	if err := decodeStrict(data, &raw); err != nil {
		return Matrix{}, err
	}

	m := raw.toMatrix()
	if err := validate(m); err != nil {
		return Matrix{}, err
	}
	return m, nil
}

// decodeStrict rejects unknown fields and anything after the first JSON value.
func decodeStrict(data []byte, dest any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dest); err != nil {
		return fmt.Errorf("decode: %w", err)
	}
	if err := dec.Decode(new(any)); !errors.Is(err, io.EOF) {
		return errors.New("decode: expected exactly one JSON value")
	}
	return nil
}

// validate checks the rules from README.md and reports every problem it finds.
func validate(m Matrix) error {
	var errs []error
	add := func(format string, args ...any) { errs = append(errs, fmt.Errorf(format, args...)) }

	if !keyPattern.MatchString(m.Key) {
		add("key %q is not kebab-case", m.Key)
	}
	if m.Version < 1 {
		add("version must be at least 1, got %d", m.Version)
	}
	if m.Name == "" {
		add("name is empty")
	}

	if n := len(m.Levels); n < minLevels || n > maxLevels {
		add("expected %d-%d levels, got %d", minLevels, maxLevels, n)
	}
	levels := make(map[string]bool, len(m.Levels))
	for i, l := range m.Levels {
		where := fmt.Sprintf("levels[%d]", i)
		checkKey(add, where, l.Key, levels)
		if l.Name == "" {
			add("%s (%s): name is empty", where, l.Key)
		}
	}

	if len(m.Groups) == 0 {
		add("no groups")
	}
	groups := make(map[string]bool, len(m.Groups))
	for i, g := range m.Groups {
		where := fmt.Sprintf("groups[%d]", i)
		checkKey(add, where, g.Key, groups)
		if g.Name == "" {
			add("%s (%s): name is empty", where, g.Key)
		}
		checkWeight(add, where, g.Weight)
	}

	if len(m.Skills) == 0 {
		add("no skills")
	}
	skills := make(map[string]bool, len(m.Skills))
	for i, s := range m.Skills {
		where := fmt.Sprintf("skills[%d] (%s)", i, s.SkillKey)
		checkKey(add, fmt.Sprintf("skills[%d]", i), s.SkillKey, skills)
		if !groups[s.Group] {
			add("%s: unknown group %q", where, s.Group)
		}
		checkWeight(add, where, s.Weight)

		for level := range s.Requirements {
			if !levels[level] {
				add("%s: requirements for unknown level %q", where, level)
			}
		}
		for _, l := range m.Levels {
			reqs := s.Requirements[l.Key]
			if n := len(reqs); n < minRequirements || n > maxRequirements {
				add("%s: level %s: expected %d-%d requirements, got %d", where, l.Key, minRequirements, maxRequirements, n)
			}
			for j, r := range reqs {
				if r.Description == "" {
					add("%s: level %s: requirements[%d]: description is empty", where, l.Key, j)
				}
				checkWeight(add, fmt.Sprintf("%s: level %s: requirements[%d]", where, l.Key, j), r.Weight)
			}
		}
	}

	return errors.Join(errs...)
}

func checkKey(add func(string, ...any), where, key string, seen map[string]bool) {
	switch {
	case !keyPattern.MatchString(key):
		add("%s: key %q is not kebab-case", where, key)
	case seen[key]:
		add("%s: duplicate key %q", where, key)
	}
	seen[key] = true
}

func checkWeight(add func(string, ...any), where string, w float64) {
	if w < 0 || w > 1 {
		add("%s: weight %v is outside 0..1", where, w)
	}
}

// Raw types mirror the JSON. Pointers tell an omitted value from an explicit zero,
// so defaults apply only to omitted fields: weight 0 is valid and means "no effect".

type rawMatrix struct {
	Key         string     `json:"key"`
	Version     int        `json:"version"`
	Name        string     `json:"name"`
	Description string     `json:"description"`
	Levels      []Level    `json:"levels"`
	Groups      []rawGroup `json:"groups"`
	Skills      []rawSkill `json:"skills"`
}

type rawGroup struct {
	Key    string   `json:"key"`
	Name   string   `json:"name"`
	Weight *float64 `json:"weight"`
}

type rawSkill struct {
	Skill        string                      `json:"skill"`
	Group        string                      `json:"group"`
	Weight       *float64                    `json:"weight"`
	Requirements map[string][]rawRequirement `json:"requirements"`
}

type rawRequirement struct {
	Description string   `json:"description"`
	Weight      *float64 `json:"weight"`
	Required    *bool    `json:"required"`
	Critical    *bool    `json:"critical"`
}

// UnmarshalJSON accepts a requirement as a plain string or as an object.
// The outer decoder's DisallowUnknownFields does not reach a custom unmarshaler,
// so the object is decoded strictly here.
func (r *rawRequirement) UnmarshalJSON(data []byte) error {
	if bytes.HasPrefix(bytes.TrimSpace(data), []byte(`"`)) {
		return json.Unmarshal(data, &r.Description)
	}
	if !bytes.HasPrefix(bytes.TrimSpace(data), []byte(`{`)) {
		return errors.New("requirement must be a string or an object")
	}

	type plain rawRequirement // without the UnmarshalJSON method
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	return dec.Decode((*plain)(r))
}

func (raw rawMatrix) toMatrix() Matrix {
	m := Matrix{
		Key:         raw.Key,
		Version:     raw.Version,
		Name:        raw.Name,
		Description: raw.Description,
		Levels:      raw.Levels,
		Groups:      make([]Group, len(raw.Groups)),
		Skills:      make([]Skill, len(raw.Skills)),
	}

	for i, g := range raw.Groups {
		m.Groups[i] = Group{Key: g.Key, Name: g.Name, Weight: orDefault(g.Weight, defaultWeight)}
	}

	for i, s := range raw.Skills {
		reqs := make(map[string][]Requirement, len(s.Requirements))
		for level, list := range s.Requirements {
			converted := make([]Requirement, len(list))
			for j, r := range list {
				converted[j] = Requirement{
					Description: r.Description,
					Weight:      orDefault(r.Weight, defaultWeight),
					Required:    orDefault(r.Required, defaultRequired),
					Critical:    orDefault(r.Critical, defaultCritical),
				}
			}
			reqs[level] = converted
		}
		m.Skills[i] = Skill{
			SkillKey:     s.Skill,
			Group:        s.Group,
			Weight:       orDefault(s.Weight, defaultWeight),
			Requirements: reqs,
		}
	}

	return m
}

// versionContentHash fingerprints what a published version consists of: levels,
// groups, skills and requirements. Name and description are left out because they
// may change without a new version (matrix-lifecycle.md, § 3). encoding/json sorts
// map keys, so the hash does not depend on map iteration order.
func versionContentHash(m Matrix) (string, error) {
	data, err := json.Marshal(struct {
		Levels []Level
		Groups []Group
		Skills []Skill
	}{m.Levels, m.Groups, m.Skills})
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}

func orDefault[T any](v *T, def T) T {
	if v == nil {
		return def
	}
	return *v
}
