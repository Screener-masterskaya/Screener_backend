package seed

import (
	"context"
	"errors"
	"testing"
)

type recordingStore struct {
	starts, commits int
	writer          *recordingWriter
}

func (s *recordingStore) WithinTransaction(_ context.Context, fn func(Writer) error) error {
	s.starts++
	if err := fn(s.writer); err != nil {
		return err
	}
	s.commits++
	return nil
}

type recordingWriter struct {
	categories             map[string]bool
	skills                 map[string]bool
	factCount, signalCount int
	signalErr              error
}

func (w *recordingWriter) UpsertEntries(_ context.Context, categories, facts []Entry) error {
	w.categories = make(map[string]bool, len(categories))
	w.skills = make(map[string]bool)
	for _, entry := range categories {
		w.categories[entry.Key] = true
	}
	w.factCount += len(facts)
	return nil
}

func (w *recordingWriter) UpsertSkill(_ context.Context, skill Entry, category string) error {
	if !w.categories[category] {
		return errors.New("category was not written first")
	}
	w.skills[skill.Key] = true
	return nil
}

func (w *recordingWriter) UpsertSignals(_ context.Context, skillKey string, signals []Entry) error {
	if !w.skills[skillKey] {
		return errors.New("skill was not written first")
	}
	w.signalCount += len(signals)
	return w.signalErr
}

func TestApplyWritesDependenciesInOneTransaction(t *testing.T) {
	catalog, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	signalCount := 0
	for _, skill := range catalog.Skills {
		signalCount += len(skill.Signals)
	}
	writer := &recordingWriter{}
	store := &recordingStore{writer: writer}
	if err := Apply(context.Background(), store); err != nil {
		t.Fatal(err)
	}
	if store.starts != 1 || store.commits != 1 || len(writer.categories) != len(catalog.Categories) ||
		len(writer.skills) != len(catalog.Skills) || writer.factCount != len(catalog.FactTypes) ||
		writer.signalCount != signalCount {
		t.Fatalf("unexpected writes: transactions=%d/%d categories=%d skills=%d facts=%d signals=%d",
			store.starts, store.commits, len(writer.categories), len(writer.skills), writer.factCount, writer.signalCount)
	}
}

func TestApplyReturnsWriteErrorWithoutCommit(t *testing.T) {
	sentinel := errors.New("cannot write signals")
	store := &recordingStore{writer: &recordingWriter{signalErr: sentinel}}
	if err := Apply(context.Background(), store); !errors.Is(err, sentinel) {
		t.Fatalf("Apply() = %v; want wrapped %v", err, sentinel)
	}
	if store.starts != 1 || store.commits != 0 {
		t.Fatalf("unexpected transactions: %d started, %d committed", store.starts, store.commits)
	}
}
