package model

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestClickHouseAuditLogCreateTableSQLCompat(t *testing.T) {
	legacySQL := clickHouseAuditLogCreateTableSQL(false)
	require.Contains(t, legacySQL, "other String DEFAULT ''")
	require.NotContains(t, legacySQL, "other JSON")

	nativeSQL := clickHouseAuditLogCreateTableSQL(true)
	require.Contains(t, nativeSQL, "other JSON")
}
