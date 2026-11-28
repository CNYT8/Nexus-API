package controller

import (
	"bufio"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestDatabaseIntegrityRejectsConcurrentScan(t *testing.T) {
	databaseIntegrityMu.Lock()
	defer databaseIntegrityMu.Unlock()
	response := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(response)
	ctx.Request = httptest.NewRequest(http.MethodGet, "/api/option/db_integrity", nil)
	CheckDatabaseIntegrity(ctx)
	require.Equal(t, http.StatusConflict, response.Code)
	var body struct {
		Success bool   `json:"success"`
		Code    string `json:"code"`
	}
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &body))
	require.False(t, body.Success)
	require.Equal(t, "db_integrity_busy", body.Code)
}

func TestIntegrityJournalPreservesAllEventsAndFinalReport(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "reports")
	journal := &integrityReportJournal{directory: directory}
	for i := 0; i < 3; i++ {
		journal.record(model.DatabaseIntegrityCheck{RunID: "test-run", Check: "data.scan", Status: "passed", Table: "escaped\nname", RowsChecked: 12})
	}
	report := model.DatabaseIntegrityReport{RunID: "test-run", Status: "warning", CompletedAt: 123, Truncated: true}
	require.True(t, journal.close(report))
	report.RecordPersistenceResult(true)
	require.True(t, saveIntegrityReport(directory, report))
	file, err := os.Open(filepath.Join(directory, "test-run.jsonl"))
	require.NoError(t, err)
	defer file.Close()
	scanner := bufio.NewScanner(file)
	count := 0
	for scanner.Scan() {
		var event map[string]interface{}
		require.NoError(t, json.Unmarshal(scanner.Bytes(), &event))
		require.Equal(t, "test-run", event["run_id"])
		count++
	}
	require.NoError(t, scanner.Err())
	require.Equal(t, 4, count)
	stored, err := os.ReadFile(filepath.Join(directory, "test-run.json"))
	require.NoError(t, err)
	var decoded model.DatabaseIntegrityReport
	require.NoError(t, json.Unmarshal(stored, &decoded))
	require.True(t, decoded.Persisted)
	require.True(t, decoded.Truncated)
	// A reused run ID must not overwrite an earlier report.
	require.False(t, saveIntegrityReport(directory, model.DatabaseIntegrityReport{RunID: "test-run", Status: "failed"}))
	unchanged, err := os.ReadFile(filepath.Join(directory, "test-run.json"))
	require.NoError(t, err)
	require.Equal(t, stored, unchanged)
	entries, err := os.ReadDir(directory)
	require.NoError(t, err)
	require.Len(t, entries, 2, "successful and refused publications must not leave temporary files")
	for _, entry := range entries {
		info, err := entry.Info()
		require.NoError(t, err)
		require.Equal(t, os.FileMode(0600), info.Mode().Perm())
	}
}

func TestIntegrityStorageFailureIsVisible(t *testing.T) {
	blocker := filepath.Join(t.TempDir(), "not-a-directory")
	require.NoError(t, os.WriteFile(blocker, []byte("existing"), 0600))
	journal := &integrityReportJournal{directory: filepath.Join(blocker, "reports")}
	journal.record(model.DatabaseIntegrityCheck{RunID: "test-run", Check: "connection", Status: "passed"})
	report := model.DatabaseIntegrityReport{RunID: "test-run", Status: "passed", Healthy: true}
	require.False(t, journal.close(report))
	require.False(t, saveIntegrityReport(journal.directory, report))
	report.RecordPersistenceResult(false)
	require.False(t, report.Persisted)
	require.Equal(t, "warning", report.Status)
	require.Equal(t, 1, report.Summary.Warning)
	require.Contains(t, report.Checks[0].Message, "未成功保存")
}
