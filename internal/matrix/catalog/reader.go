// Package catalog defines read operations for the matrix library.
package catalog

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
)

// ErrMatrixNotFound indicates that a matrix is missing or unavailable in the library.
var ErrMatrixNotFound = errors.New("matrix not found")

// Reader exposes non-archived public system matrices with a published version.
// Each result's contents come from its current published version only.
type Reader interface {
	// ListMatrices returns a page ordered by created_at DESC, id DESC.
	// An exhausted position returns empty Items and a nil Next. Read failures return an error.
	ListMatrices(ctx context.Context, params ListParams) (MatrixPage, error)

	// GetMatrix looks up a Matrix ID. Missing and unavailable matrices return
	// ErrMatrixNotFound. Read failures return a distinct error.
	GetMatrix(ctx context.Context, matrixID uuid.UUID) (MatrixDetail, error)
}

// ListParams specifies the size and starting position of a page.
type ListParams struct {
	Limit int       // Positive maximum page size.
	After *Position // Exclusive boundary. Nil starts at the first page.
}

// Position holds the sort keys of the last returned matrix.
type Position struct {
	CreatedAt time.Time
	MatrixID  uuid.UUID
}

// MatrixPage holds a page of results. Next is set only when more items exist.
type MatrixPage struct {
	Items []MatrixSummary
	Next  *Position
}

// MatrixSummary describes a matrix and its current published version.
type MatrixSummary struct {
	ID                uuid.UUID
	Name              string
	Description       *string
	Levels            []LevelSummary // Ordered by ascending Order within the version.
	RequirementsCount int64          // Counts all version requirements regardless of Skill activity.
}

// MatrixDetail includes the published version ID and its competency groups.
type MatrixDetail struct {
	MatrixSummary
	MatrixVersionID uuid.UUID
	Groups          []GroupSummary // Ordered by ascending Order within the version.
}

// LevelSummary describes a level in a published version.
type LevelSummary struct {
	ID          uuid.UUID
	Key         string
	Name        string
	Description *string
	Order       int
}

// GroupSummary describes a competency group in a published version.
type GroupSummary struct {
	ID     uuid.UUID
	Name   string
	Weight float64
	Order  int
}
