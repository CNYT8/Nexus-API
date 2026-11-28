package controller

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sync"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
)

// Limit the expensive manual scan to one request per application process. No
// database lease is written: inspection remains read-only for every target DB.
var databaseIntegrityMu sync.Mutex

type integrityReportJournal struct {
	directory string
	file      *os.File
	encoder   *json.Encoder
	failed    bool
	closed    bool
}

func (journal *integrityReportJournal) record(check model.DatabaseIntegrityCheck) {
	// JSON escapes newlines in catalog identifiers and produces one log record
	// per check. Only sanitized findings reach this boundary, never SQL or rows.
	line, err := json.Marshal(check)
	if err != nil {
		journal.failed = true
		return
	}
	_, _ = fmt.Fprintf(common.LogWriter, "[DB_INTEGRITY] %s\n", line)
	if journal.failed || journal.closed {
		return
	}
	if journal.file == nil {
		if err := os.MkdirAll(journal.directory, 0700); err != nil {
			journal.failed = true
			return
		}
		file, err := os.OpenFile(filepath.Join(journal.directory, check.RunID+".jsonl"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			journal.failed = true
			return
		}
		journal.file = file
		journal.encoder = json.NewEncoder(file)
	}
	if err := journal.encoder.Encode(check); err != nil {
		journal.failed = true
	}
}

func (journal *integrityReportJournal) close(report model.DatabaseIntegrityReport) bool {
	journal.closed = true
	if journal.file == nil {
		return false
	}
	if !journal.failed {
		if err := journal.encoder.Encode(map[string]any{
			"run_id": report.RunID, "completed_at": report.CompletedAt,
			"status": report.Status, "summary": report.Summary, "truncated": report.Truncated,
		}); err != nil {
			journal.failed = true
		}
	}
	if err := journal.file.Sync(); err != nil {
		journal.failed = true
	}
	if err := journal.file.Close(); err != nil {
		journal.failed = true
	}
	return !journal.failed
}

func saveIntegrityReport(directory string, report model.DatabaseIntegrityReport) bool {
	if report.RunID == "" || filepath.Base(report.RunID) != report.RunID {
		return false
	}
	if err := os.MkdirAll(directory, 0700); err != nil {
		return false
	}
	temporary, err := os.CreateTemp(directory, report.RunID+".json.tmp-*")
	if err != nil {
		return false
	}
	temporaryName := temporary.Name()
	defer func() { _ = os.Remove(temporaryName) }()
	if err := temporary.Chmod(0600); err != nil {
		_ = temporary.Close()
		return false
	}
	if err := json.NewEncoder(temporary).Encode(report); err != nil {
		_ = temporary.Close()
		return false
	}
	if err := temporary.Sync(); err != nil {
		_ = temporary.Close()
		return false
	}
	if err := temporary.Close(); err != nil {
		return false
	}
	// Link creates the final name without replacing a previous run. Both names
	// are in one directory, so the publication is atomic after the file fsync.
	finalName := filepath.Join(directory, report.RunID+".json")
	if err := os.Link(temporaryName, finalName); err != nil {
		return false
	}
	saved := false
	defer func() {
		if !saved {
			// This call created the link; an earlier report is never removed.
			_ = os.Remove(finalName)
		}
	}()
	if err := os.Remove(temporaryName); err != nil {
		return false
	}
	if directoryFile, err := os.Open(directory); err == nil {
		directorySynced := directoryFile.Sync() == nil
		directoryClosed := directoryFile.Close() == nil
		saved = directorySynced && directoryClosed
	}
	return saved
}

func CheckDatabaseIntegrity(c *gin.Context) {
	if !databaseIntegrityMu.TryLock() {
		c.JSON(http.StatusConflict, gin.H{"success": false, "message": "数据库完整性检查正在执行中，请稍后重试", "code": "db_integrity_busy"})
		return
	}
	defer databaseIntegrityMu.Unlock()
	directory := filepath.Join(*common.LogDir, "db-integrity")
	journal := &integrityReportJournal{directory: directory}
	report := model.CheckDatabaseIntegrityContext(c.Request.Context(), journal.record)
	journalSaved := journal.close(report)
	report.RecordPersistenceResult(journalSaved)
	if !saveIntegrityReport(directory, report) && journalSaved {
		report.RecordPersistenceResult(false)
	}
	common.SysLog(fmt.Sprintf("database integrity run=%s status=%s tables=%d/%d checks=%+v persisted=%t", report.RunID, report.Status, report.CheckedTables, report.TotalTables, report.Summary, report.Persisted))
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "", "data": report})
}
