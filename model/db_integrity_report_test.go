package model

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestIntegrityReportRetainsCountsAndStreamsAfterTruncation(t *testing.T) {
	var streamed int
	report := newDatabaseIntegrityReport(func(check DatabaseIntegrityCheck) {
		streamed++
		require.NotEmpty(t, check.RunID)
	})
	for i := 0; i < integrityReportCheckLimit; i++ {
		report.addCheck(DatabaseIntegrityCheck{Check: "column", Status: "passed", Message: "checked"})
	}
	report.addCheck(DatabaseIntegrityCheck{Check: "late_corruption", Status: "error", Count: 12})
	report.finish()
	require.True(t, report.Truncated)
	require.Len(t, report.Checks, integrityReportCheckLimit)
	require.Equal(t, integrityReportCheckLimit+1, streamed)
	require.Equal(t, 1, report.Summary.Error)
	require.False(t, report.Healthy)
	require.Equal(t, "failed", report.Status)
}

func TestIntegrityReportSeparatesUnsupportedFromInterrupted(t *testing.T) {
	report := newDatabaseIntegrityReport(nil)
	report.addCheck(DatabaseIntegrityCheck{Check: "offline_storage", Status: "unsupported"})
	report.finish()
	require.True(t, report.Healthy)
	require.Equal(t, "warning", report.Status)
	report.interrupted = true
	report.finish()
	require.False(t, report.Healthy)
	require.Equal(t, "incomplete", report.Status)
	report.RecordPersistenceResult(false)
	require.False(t, report.Persisted)
	require.Equal(t, "incomplete", report.Status)
	require.Equal(t, "report_storage", report.Checks[len(report.Checks)-1].Check)
}

func TestIntegrityEscapesIdentifiersAndBoundsDiagnosticText(t *testing.T) {
	require.Equal(t, `"a""b"`, quoteIdentifierReadOnly("postgres", `a"b`))
	require.Equal(t, "`a``b`", quoteIdentifierReadOnly("mysql", "a`b"))
	report := newDatabaseIntegrityReport(nil)
	report.addCheck(DatabaseIntegrityCheck{Check: "unknown", Table: "table\n[ERROR] forged", Status: "warning"})
	require.NotContains(t, report.Checks[0].Table, "\n")
	require.Contains(t, report.Checks[0].Table, "table [ERROR] forged")
}

func TestIntegrityMergesSessionsSharingOnePool(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	pool, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = pool.Close() })
	oldDB, oldLogs, oldMeta := DB, LOG_DB, LogMetaDB
	t.Cleanup(func() { DB, LOG_DB, LogMetaDB = oldDB, oldLogs, oldMeta })
	DB, LOG_DB, LogMetaDB = db, db.Session(&gorm.Session{NewDB: true}), db
	require.NotSame(t, DB, LOG_DB)
	require.True(t, sameIntegrityDatabase(DB, LOG_DB))
	targets := integrityDatabaseTargets()
	require.Len(t, targets, 1)
	require.Len(t, targets[0].specs, len(primaryDBModelSpecs()))
}

func TestIntegrityQueryFailureDistinguishesPermissionsAndCancellation(t *testing.T) {
	for _, test := range []struct {
		name   string
		err    error
		status string
	}{
		{"canceled", context.Canceled, "skipped"},
		{"deadline", context.DeadlineExceeded, "skipped"},
		{"mysql permission", &mysql.MySQLError{Number: 1142}, "unsupported"},
		{"mysql unsupported", &mysql.MySQLError{Number: 1235}, "unsupported"},
		{"mysql timeout", &mysql.MySQLError{Number: 3024}, "skipped"},
		{"mysql corruption", &mysql.MySQLError{Number: 1034}, "error"},
		{"postgres permission", &pgconn.PgError{Code: "42501"}, "unsupported"},
		{"postgres canceled", &pgconn.PgError{Code: "57014"}, "skipped"},
		{"postgres corruption", &pgconn.PgError{Code: "XX001"}, "error"},
		{"unknown", errors.New("hidden driver details"), "error"},
	} {
		t.Run(test.name, func(t *testing.T) {
			require.Equal(t, test.status, integrityQueryFailure(fmt.Errorf("inspection: %w", test.err)))
		})
	}
}

func TestIntegrityCancellationIsIncompleteAndCountsUnvisitedTables(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	pool, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = pool.Close() })
	oldDB, oldLogs, oldMeta := DB, LOG_DB, LogMetaDB
	t.Cleanup(func() { DB, LOG_DB, LogMetaDB = oldDB, oldLogs, oldMeta })
	DB, LOG_DB, LogMetaDB = db, db, nil
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	report := CheckDatabaseIntegrityContext(ctx, nil)
	require.Equal(t, "incomplete", report.Status)
	require.False(t, report.Healthy)
	require.Zero(t, report.CheckedTables)
	require.Equal(t, len(primaryDBModelSpecs()), report.TotalTables)
	require.GreaterOrEqual(t, report.Summary.Skipped, 2)
	require.GreaterOrEqual(t, report.CompletedAt, report.CheckedAt)
}
