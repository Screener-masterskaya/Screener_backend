// Package postgres implements the matrix catalog reader in PostgreSQL.
package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Screener-masterskaya/Screener_backend/internal/matrix/catalog"
)

// Reader reads the matrix library using a caller-owned connection pool.
type Reader struct {
	pool *pgxpool.Pool
}

var _ catalog.Reader = (*Reader)(nil)

// New creates a reader using pool.
func New(pool *pgxpool.Pool) *Reader {
	return &Reader{pool: pool}
}

func (r *Reader) ListMatrices(ctx context.Context, params catalog.ListParams) (catalog.MatrixPage, error) {
	if params.Limit < 1 || int64(params.Limit) == math.MaxInt64 {
		return catalog.MatrixPage{}, fmt.Errorf("list matrices: invalid limit %d", params.Limit)
	}

	var afterCreatedAt, afterID any
	if params.After != nil {
		afterCreatedAt, afterID = params.After.CreatedAt, params.After.MatrixID
	}
	rows, err := r.pool.Query(ctx, listMatricesSQL, afterCreatedAt, afterID, int64(params.Limit)+1)
	if err != nil {
		return catalog.MatrixPage{}, fmt.Errorf("list matrices: %w", err)
	}
	defer rows.Close()

	page := catalog.MatrixPage{Items: []catalog.MatrixSummary{}}
	var last catalog.Position
	for rows.Next() {
		if len(page.Items) == params.Limit {
			page.Next = &last
			continue
		}

		var item catalog.MatrixSummary
		var levels []byte
		if err := rows.Scan(&item.ID, &item.Name, &item.Description, &levels, &item.RequirementsCount, &last.CreatedAt); err != nil {
			return catalog.MatrixPage{}, fmt.Errorf("scan matrix summary: %w", err)
		}
		if err := json.Unmarshal(levels, &item.Levels); err != nil {
			return catalog.MatrixPage{}, fmt.Errorf("decode matrix levels: %w", err)
		}
		page.Items = append(page.Items, item)
		last.MatrixID = item.ID
	}
	if err := rows.Err(); err != nil {
		return catalog.MatrixPage{}, fmt.Errorf("read matrix page: %w", err)
	}
	return page, nil
}

func (r *Reader) GetMatrix(ctx context.Context, matrixID uuid.UUID) (catalog.MatrixDetail, error) {
	var detail catalog.MatrixDetail
	var levels, groups []byte
	err := r.pool.QueryRow(ctx, getMatrixSQL, matrixID).Scan(
		&detail.ID, &detail.Name, &detail.Description, &levels, &detail.RequirementsCount,
		&detail.MatrixVersionID, &groups,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return catalog.MatrixDetail{}, catalog.ErrMatrixNotFound
	}
	if err != nil {
		return catalog.MatrixDetail{}, fmt.Errorf("get matrix: %w", err)
	}
	if err := json.Unmarshal(levels, &detail.Levels); err != nil {
		return catalog.MatrixDetail{}, fmt.Errorf("decode matrix levels: %w", err)
	}
	if err := json.Unmarshal(groups, &detail.Groups); err != nil {
		return catalog.MatrixDetail{}, fmt.Errorf("decode matrix groups: %w", err)
	}
	return detail, nil
}
