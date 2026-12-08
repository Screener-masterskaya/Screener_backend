package seed

import (
	"fmt"

	"github.com/google/uuid"
)

// namespace makes the IDs of system templates deterministic (UUID v5).
// Never change it: the IDs of already seeded matrices depend on it.
var namespace = uuid.MustParse("6c1c105a-5794-4de4-a0fa-649f78a1ba66")

// MatrixID is the stable ID of a system matrix. The ER model has no matrix key,
// so a repeated seed finds "the same" matrix by this ID.
func MatrixID(matrixKey string) uuid.UUID {
	return uuid.NewSHA1(namespace, []byte("matrix/"+matrixKey))
}

// groupLogicalID keeps a group's identity across versions of one template
// (matrix-lifecycle.md, § 4): record IDs change, logical IDs do not.
func groupLogicalID(matrixKey, groupKey string) uuid.UUID {
	return uuid.NewSHA1(namespace, []byte("group/"+matrixKey+"/"+groupKey))
}

// requirementLogicalID identifies the n-th requirement of a skill on a level.
func requirementLogicalID(matrixKey, skillKey, levelKey string, n int) uuid.UUID {
	return uuid.NewSHA1(namespace, fmt.Appendf(nil, "requirement/%s/%s/%s/%d", matrixKey, skillKey, levelKey, n))
}
