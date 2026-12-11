package postgres

const selectAvailableMatricesSQL = `
    SELECT m.id, m.name, NULLIF(m.description, '') AS description, m.created_at,
           v.id AS version_id
    FROM matrices m
    JOIN matrix_versions v ON v.matrix_id = m.id AND v.status = 'published'
    WHERE m.scope = 'system' AND m.visibility = 'public' AND m.archived_at IS NULL`

// Each aggregate contributes at most one row per selected version.
const summaryCTEsSQL = `,
level_rows AS (
    SELECT l.matrix_version_id,
           jsonb_agg(jsonb_build_object(
               'id', l.id, 'key', l.key, 'name', l.name,
               'description', NULLIF(l.description, ''), 'order', l.position
           ) ORDER BY l.position) AS items
    FROM levels l
    JOIN selected s ON s.version_id = l.matrix_version_id
    GROUP BY l.matrix_version_id
), requirement_counts AS (
    SELECT r.matrix_version_id, count(*) AS total
    FROM level_requirements r
    JOIN selected s ON s.version_id = r.matrix_version_id
    GROUP BY r.matrix_version_id
)`

const summaryColumnsSQL = `
SELECT s.id, s.name, s.description, COALESCE(l.items, '[]'::jsonb) AS levels,
       COALESCE(r.total, 0) AS requirements_count`

const summaryJoinsSQL = `
FROM selected s
LEFT JOIN level_rows l ON l.matrix_version_id = s.version_id
LEFT JOIN requirement_counts r ON r.matrix_version_id = s.version_id`

const listMatricesSQL = `WITH selected AS (` + selectAvailableMatricesSQL + `
      AND ($1::timestamptz IS NULL OR (m.created_at, m.id) < ($1::timestamptz, $2::uuid))
    ORDER BY m.created_at DESC, m.id DESC
    LIMIT $3::bigint
)` + summaryCTEsSQL + summaryColumnsSQL + `, s.created_at` + summaryJoinsSQL + `
ORDER BY s.created_at DESC, s.id DESC`

const getMatrixSQL = `WITH selected AS (` + selectAvailableMatricesSQL + `
      AND m.id = $1::uuid
)` + summaryCTEsSQL + `,
group_rows AS (
    SELECT g.matrix_version_id,
           jsonb_agg(jsonb_build_object(
               'id', g.id, 'name', g.name, 'weight', g.weight, 'order', g.position
           ) ORDER BY g.position) AS items
    FROM competency_groups g
    JOIN selected s ON s.version_id = g.matrix_version_id
    GROUP BY g.matrix_version_id
)` + summaryColumnsSQL + `, s.version_id, COALESCE(g.items, '[]'::jsonb) AS groups` + summaryJoinsSQL + `
LEFT JOIN group_rows g ON g.matrix_version_id = s.version_id`
