package seed

import (
	"context"
	"fmt"
)

// Store runs dictionary writes in a single transaction. Returning an error from
// fn must roll back all writes.
type Store interface {
	WithinTransaction(ctx context.Context, fn func(Writer) error) error
}

// Writer upserts system records without changing existing IDs or overwriting
// organization and personal records. A signal belongs to one system skill.
type Writer interface {
	UpsertEntries(ctx context.Context, categories, factTypes []Entry) error
	UpsertSkill(ctx context.Context, skill Entry, categoryKey string) error
	UpsertSignals(ctx context.Context, skillKey string, signals []Entry) error
}

// Apply validates the embedded catalog before opening the transaction.
func Apply(ctx context.Context, store Store) error {
	catalog, err := Load()
	if err != nil {
		return err
	}
	return store.WithinTransaction(ctx, func(w Writer) error {
		if err := w.UpsertEntries(ctx, catalog.Categories, catalog.FactTypes); err != nil {
			return fmt.Errorf("upsert dictionary entries: %w", err)
		}
		for _, skill := range catalog.Skills {
			if err := w.UpsertSkill(ctx, skill.Entry, skill.Category); err != nil {
				return fmt.Errorf("upsert skill %q: %w", skill.Key, err)
			}
			if len(skill.Signals) > 0 {
				if err := w.UpsertSignals(ctx, skill.Key, skill.Signals); err != nil {
					return fmt.Errorf("upsert signals for skill %q: %w", skill.Key, err)
				}
			}
		}
		return nil
	})
}
