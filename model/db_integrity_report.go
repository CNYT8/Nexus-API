package model

import (
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
)

// DatabaseIntegrityCheck describes one registered rule. Count is the total
// number of findings, not the number of examples retained in Message.
// Never put row values, credentials, SQL text or raw driver errors in a check.
type DatabaseIntegrityCheck struct {
	RunID       string `json:"run_id,omitempty"`
	Check       string `json:"check"`
	Database    string `json:"database,omitempty"`
	Table       string `json:"table,omitempty"`
	Object      string `json:"object,omitempty"`
	Status      string `json:"status"`
	Expected    string `json:"expected,omitempty"`
	Actual      string `json:"actual,omitempty"`
	Message     string `json:"message"`
	Count       int64  `json:"count,omitempty"`
	RowsChecked int64  `json:"rows_checked,omitempty"`
}

type DatabaseIntegritySummary struct {
	Passed      int `json:"passed"`
	Error       int `json:"error"`
	Warning     int `json:"warning"`
	Skipped     int `json:"skipped"`
	Unsupported int `json:"unsupported"`
}

type DatabaseIntegrityReport struct {
	RunID         string                   `json:"run_id"`
	Status        string                   `json:"status"`
	Healthy       bool                     `json:"healthy"`
	CheckedAt     int64                    `json:"checked_at"`
	CompletedAt   int64                    `json:"completed_at"`
	DurationMS    int64                    `json:"duration_ms"`
	MainDialect   string                   `json:"main_dialect"`
	LogDialect    string                   `json:"log_dialect"`
	SeparateLogDB bool                     `json:"separate_log_db"`
	TotalTables   int                      `json:"total_tables"`
	CheckedTables int                      `json:"checked_tables"`
	Checks        []DatabaseIntegrityCheck `json:"checks"`
	Summary       DatabaseIntegritySummary `json:"summary"`
	Truncated     bool                     `json:"truncated"`
	Persisted     bool                     `json:"persisted"`
	Issues        []string                 `json:"issues"`
	Warnings      []string                 `json:"warnings"`
	Logs          []string                 `json:"logs"`

	started     time.Time
	interrupted bool
	sink        func(DatabaseIntegrityCheck)
}

const integrityReportCheckLimit = 5000

func newDatabaseIntegrityReport(sink func(DatabaseIntegrityCheck)) DatabaseIntegrityReport {
	now := time.Now()
	return DatabaseIntegrityReport{
		RunID: uuid.NewString(), Healthy: true, CheckedAt: now.Unix(),
		Checks: []DatabaseIntegrityCheck{}, Issues: []string{}, Warnings: []string{}, Logs: []string{},
		started: now, sink: sink,
	}
}

// Limit unexpected catalog identifiers and remove control characters. Callers
// still must not supply sensitive content; truncation is not secret redaction.
func integrityReportText(value string) string {
	value = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, value)
	const limit = 2048
	if len([]rune(value)) > limit {
		return string([]rune(value)[:limit]) + "…"
	}
	return value
}

func (report *DatabaseIntegrityReport) addCheck(check DatabaseIntegrityCheck) {
	check.RunID = report.RunID
	check.Check = integrityReportText(check.Check)
	check.Database = integrityReportText(check.Database)
	check.Table = integrityReportText(check.Table)
	check.Object = integrityReportText(check.Object)
	check.Expected = integrityReportText(check.Expected)
	check.Actual = integrityReportText(check.Actual)
	check.Message = integrityReportText(check.Message)
	switch check.Status {
	case "passed":
		report.Summary.Passed++
	case "error":
		report.Summary.Error++
		report.Healthy = false
	case "warning":
		report.Summary.Warning++
	case "skipped":
		report.Summary.Skipped++
	case "unsupported":
		report.Summary.Unsupported++
	default:
		check.Status = "skipped"
		report.Summary.Skipped++
		report.interrupted = true
	}
	if report.sink != nil {
		report.sink(check)
	}
	if len(report.Checks) >= integrityReportCheckLimit {
		report.Truncated = true
		return
	}
	report.Checks = append(report.Checks, check)
	message := fmt.Sprintf("%s %s %s: %s", check.Database, check.Table, check.Object, check.Message)
	message = strings.TrimSpace(message)
	report.Logs = append(report.Logs, "["+strings.ToUpper(check.Status)+"] "+message)
	if check.Status == "error" {
		report.Issues = append(report.Issues, message)
	} else if check.Status == "warning" || check.Status == "skipped" || check.Status == "unsupported" {
		report.Warnings = append(report.Warnings, message)
	}
}

// RecordPersistenceResult is called only by the report delivery boundary. A
// failed disk write must be visible even when all database checks passed.
func (report *DatabaseIntegrityReport) RecordPersistenceResult(saved bool) {
	report.Persisted = saved
	if !saved {
		report.addCheck(DatabaseIntegrityCheck{Check: "report_storage", Status: "warning", Message: "完整报告或逐项日志未成功保存；请立即导出当前报告"})
		if report.Status == "passed" {
			report.Status = "warning"
		}
	}
}

func (report *DatabaseIntegrityReport) finish() {
	report.CompletedAt = time.Now().Unix()
	report.DurationMS = time.Since(report.started).Milliseconds()
	report.Status = "passed"
	if report.Summary.Warning+report.Summary.Unsupported+report.Summary.Skipped > 0 {
		report.Status = "warning"
	}
	if report.Summary.Error > 0 {
		report.Status = "failed"
	}
	if report.interrupted {
		report.Status = "incomplete"
		report.Healthy = false
	}
}
