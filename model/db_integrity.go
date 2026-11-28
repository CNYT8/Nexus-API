package model

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	"gorm.io/gorm/schema"
)

const DatabaseIntegrityTimeout = 2 * time.Minute

// Use each connection's GORM schema cache: table prefixes/naming strategies may
// differ between the primary DB and a separate log DB.
func integrityModelSchema(db *gorm.DB, value interface{}) (*schema.Schema, error) {
	statement := &gorm.Statement{DB: db}
	err := statement.Parse(value)
	return statement.Schema, err
}

type integrityDatabaseTarget struct {
	db      *gorm.DB
	label   string
	specs   []modelSpec
	primary bool
}

// CheckDatabaseIntegrity retains the internal API used by migration regressions.
// All inspection is read-only; report persistence belongs to the HTTP boundary.
func CheckDatabaseIntegrity() DatabaseIntegrityReport {
	return CheckDatabaseIntegrityContext(context.Background(), nil)
}

// CheckDatabaseIntegrityContext inspects registered schemas and rules. A bounded
// scan may be incomplete; neither Healthy nor a passed rule asserts byte coverage.
func CheckDatabaseIntegrityContext(ctx context.Context, sink func(DatabaseIntegrityCheck)) (report DatabaseIntegrityReport) {
	ctx, cancel := context.WithTimeout(ctx, DatabaseIntegrityTimeout)
	defer cancel()
	report = newDatabaseIntegrityReport(sink)
	defer func() {
		if ctx.Err() != nil {
			report.interrupted = true
			report.addCheck(DatabaseIntegrityCheck{Check: "execution", Status: "skipped", Message: "检查已超时或请求已取消；未完成项目不能视为通过"})
		}
		report.finish()
	}()
	if DB == nil {
		report.interrupted = true
		report.addCheck(DatabaseIntegrityCheck{Check: "connection", Database: "main", Status: "error", Message: "主数据库未初始化"})
		return report
	}
	report.MainDialect = DB.Dialector.Name()
	report.LogDialect = report.MainDialect
	report.SeparateLogDB = LOG_DB != nil && !sameIntegrityDatabase(DB, LOG_DB)
	if LOG_DB != nil {
		report.LogDialect = LOG_DB.Dialector.Name()
	}
	targets := integrityDatabaseTargets()
	for _, target := range targets {
		report.TotalTables += len(target.specs)
	}
	for _, target := range targets {
		if ctx.Err() != nil {
			report.addCheck(DatabaseIntegrityCheck{Check: "database", Database: target.label, Status: "skipped", Message: "执行中断，此数据库尚未检查"})
			continue
		}
		inspectIntegrityTarget(ctx, target, &report)
	}
	if IsClickHouseLogDB() && LogMetaDB == nil {
		report.interrupted = true
		report.addCheck(DatabaseIntegrityCheck{Check: "connection", Database: "log_metadata", Status: "error", Message: "ClickHouse 日志辅助关系库未初始化"})
	}
	report.addCheck(DatabaseIntegrityCheck{Check: "coverage", Status: "unsupported", Message: "范围为当前连接可访问的数据库对象、已登记模型及规则；不证明每个字节有业务价值，不覆盖备份、Redis、外部文件或任意自定义业务语义"})
	return report
}

// GORM sessions can share a pool without sharing the same *gorm.DB pointer.
// Merge their registries so ClickHouse metadata on the primary DB is inspected
// once and is not reported as an unknown table by the other logical role.
func sameIntegrityDatabase(a, b *gorm.DB) bool {
	if a == nil || b == nil {
		return a == b
	}
	if a == b {
		return true
	}
	ap, ae := a.DB()
	bp, be := b.DB()
	return ae == nil && be == nil && ap == bp
}

func integrityDatabaseTargets() []integrityDatabaseTarget {
	var targets []integrityDatabaseTarget
	add := func(db *gorm.DB, label string, specs []modelSpec, primary bool) {
		if db == nil {
			return
		}
		for i := range targets {
			if sameIntegrityDatabase(targets[i].db, db) {
				targets[i].specs = mergeIntegritySpecs(db, targets[i].specs, specs)
				targets[i].primary = targets[i].primary || primary
				return
			}
		}
		targets = append(targets, integrityDatabaseTarget{db: db, label: label, specs: mergeIntegritySpecs(db, nil, specs), primary: primary})
	}
	add(DB, "main", primaryDBModelSpecs(), true)
	add(LOG_DB, "logs", logDBModelSpecs(), false)
	if IsClickHouseLogDB() {
		add(LogMetaDB, "log_metadata", logMetadataModelSpecs(true), false)
	}
	return targets
}

func mergeIntegritySpecs(db *gorm.DB, existing, additional []modelSpec) []modelSpec {
	result := append([]modelSpec{}, existing...)
	seen := map[string]bool{}
	for _, spec := range existing {
		s, err := integrityModelSchema(db, spec.Model)
		if err == nil {
			seen[s.Table] = true
		}
	}
	for _, spec := range additional {
		s, err := integrityModelSchema(db, spec.Model)
		if err != nil || !seen[s.Table] {
			result = append(result, spec)
		}
		if err == nil {
			seen[s.Table] = true
		}
	}
	return result
}

func inspectIntegrityTarget(ctx context.Context, target integrityDatabaseTarget, report *DatabaseIntegrityReport) {
	emit := func(check DatabaseIntegrityCheck) {
		if check.Status == "skipped" {
			switch check.Check {
			case "data.scan", "data.coverage", "business", "business.rule", "business.rules", "snapshot", "log_ids", "log_id_sequence", "physical", "foreign_key_data", "btree_storage":
				report.interrupted = true
			case "business.wallet_reconciliation":
				if check.Object != "baseline_not_initialized" {
					report.interrupted = true
				}
			}
		}
		if check.Database == "" {
			check.Database = target.label
		}
		report.addCheck(check)
	}
	// GORM errors can interpolate scanned values or SQL parameters. Integrity
	// findings use static messages and object names; silence the SQL logger here.
	db := target.db.Session(&gorm.Session{Logger: logger.Default.LogMode(logger.Silent)}).WithContext(ctx)
	pool, err := db.DB()
	if err != nil || pool.PingContext(ctx) != nil {
		report.interrupted = true
		emit(DatabaseIntegrityCheck{Check: "connection", Status: "error", Message: "数据库连接不可用；连接细节未写入报告"})
		return
	}
	emit(DatabaseIntegrityCheck{Check: "connection", Status: "passed", Message: "数据库连接可用"})
	actual, engineIssues, err := loadDatabaseTableColumnsReadOnly(db, db.Dialector.Name())
	if err != nil {
		report.interrupted = true
		emit(DatabaseIntegrityCheck{Check: "catalog", Status: "error", Message: "无法读取数据库对象目录，检查未完成"})
		return
	}
	for _, issue := range engineIssues {
		emit(DatabaseIntegrityCheck{Check: "storage_engine", Status: "error", Message: issue})
	}
	expected := map[string]struct{}{}
	var schemas []*schema.Schema
	for _, spec := range target.specs {
		s, parseErr := integrityModelSchema(db, spec.Model)
		if parseErr != nil {
			report.interrupted = true
			emit(DatabaseIntegrityCheck{Check: "model", Object: spec.Name, Status: "error", Message: "无法解析已登记模型"})
			continue
		}
		expected[strings.ToLower(s.Table)] = struct{}{}
		if ctx.Err() != nil {
			emit(DatabaseIntegrityCheck{Check: "table", Table: s.Table, Status: "skipped", Message: "执行中断，此表尚未检查"})
			continue
		}
		if _, exists := actual[strings.ToLower(s.Table)]; !exists {
			emit(DatabaseIntegrityCheck{Check: "table", Table: s.Table, Status: "error", Message: "缺少已登记的数据表"})
			continue
		}
		report.CheckedTables++
		if db.Dialector.Name() != "clickhouse" {
			inspectIntegritySchema(db, s, emit)
		}
		schemas = append(schemas, s)
	}
	inspectIntegrityEngine(db, emit)
	if target.primary && ctx.Err() == nil {
		// Archives are known preserved data. Receipt validity does not prove a
		// byte-for-byte copy: destinations may legitimately have changed since.
		adapt := func(status string) func(string) {
			return func(message string) {
				emit(DatabaseIntegrityCheck{Check: "compatibility_archive", Status: status, Message: message})
			}
		}
		inspectCompatibilityArchives(db, target.label, actual, expected, report, adapt("passed"), adapt("error"), adapt("warning"))
	}
	inspectIntegrityObjects(db, expected, emit)
	if ctx.Err() != nil {
		return
	}
	if db.Dialector.Name() == "clickhouse" {
		emit(DatabaseIntegrityCheck{Check: "snapshot", Status: "unsupported", Message: "ClickHouse 与辅助关系库不共享事务快照；跨库时间点一致性未验证"})
		for _, s := range schemas {
			inspectIntegrityTableData(db, s, emit)
		}
		return
	}
	// MyISAM and other nontransactional engines cannot provide the snapshot
	// required by the wallet aggregate. Do not produce false mismatches.
	consistent := true
	if db.Dialector.Name() == "mysql" {
		var count int64
		if err := db.Raw("SELECT COUNT(*) FROM information_schema.TABLES WHERE TABLE_SCHEMA = DATABASE() AND TABLE_TYPE = 'BASE TABLE' AND (ENGINE IS NULL OR UPPER(ENGINE) <> 'INNODB')").Scan(&count).Error; err != nil || count != 0 {
			consistent = false
		}
	}
	options := &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true}
	if db.Dialector.Name() == "sqlite" {
		// SQLite's deferred read transaction pins a snapshot on its first SELECT;
		// its driver does not implement database/sql read-only/isolation options.
		options = &sql.TxOptions{}
	}
	tx := db.Begin(options)
	if tx.Error != nil {
		report.interrupted = true
		emit(DatabaseIntegrityCheck{Check: "snapshot", Status: "skipped", Message: "无法建立一致性读取事务，数据与账务检查未执行"})
		return
	}
	defer tx.Rollback()
	if consistent {
		emit(DatabaseIntegrityCheck{Check: "snapshot", Status: "passed", Message: "数据扫描与账务检查使用同一数据库事务快照"})
	} else {
		emit(DatabaseIntegrityCheck{Check: "snapshot", Status: "unsupported", Message: "包含非 InnoDB 表或引擎信息不可读；逐表扫描不提供跨表一致性保证"})
	}
	for _, s := range schemas {
		if ctx.Err() != nil {
			emit(DatabaseIntegrityCheck{Check: "data.scan", Table: s.Table, Status: "skipped", Message: "执行中断，此表数据尚未扫描"})
			continue
		}
		if !integritySnapshotStep(tx, func() { inspectIntegrityTableData(tx, s, emit) }, emit) {
			report.interrupted = true
			return
		}
	}
	if target.primary && ctx.Err() == nil {
		if consistent {
			if !integritySnapshotStep(tx, func() { inspectIntegrityBusiness(tx, emit) }, emit) {
				report.interrupted = true
			}
		} else {
			emit(DatabaseIntegrityCheck{Check: "business", Status: "skipped", Message: "无法保证跨表一致性，未进行钱包及业务关系对账"})
		}
	}
}

// A PostgreSQL statement error aborts its transaction. Recover to a savepoint
// after each read step so one malformed table cannot poison all later scans.
// Savepoints change only transaction state; the outer transaction is rolled back.
func integritySnapshotStep(tx *gorm.DB, inspect func(), emit func(DatabaseIntegrityCheck)) bool {
	if tx.Dialector.Name() != "postgres" {
		inspect()
		return true
	}
	if tx.Exec("SAVEPOINT integrity_scan").Error != nil {
		emit(DatabaseIntegrityCheck{Check: "snapshot", Status: "skipped", Message: "无法隔离读取步骤，一致性检查未完成"})
		return false
	}
	inspect()
	if tx.Exec("ROLLBACK TO SAVEPOINT integrity_scan").Error != nil || tx.Exec("RELEASE SAVEPOINT integrity_scan").Error != nil {
		emit(DatabaseIntegrityCheck{Check: "snapshot", Status: "skipped", Message: "读取事务无法继续，剩余检查未执行"})
		return false
	}
	return true
}

// Kept for focused migration tests and older in-package callers.
func inspectDBTarget(db *gorm.DB, label string, specs []modelSpec, report *DatabaseIntegrityReport, addInfo, addIssue, addWarning func(string)) {
	prior := report.sink
	report.sink = func(check DatabaseIntegrityCheck) {
		if prior != nil {
			prior(check)
		}
		switch check.Status {
		case "error":
			addIssue(check.Message)
		case "passed":
			addInfo(check.Message)
		default:
			addWarning(check.Message)
		}
	}
	defer func() { report.sink = prior }()
	ctx, cancel := context.WithTimeout(context.Background(), DatabaseIntegrityTimeout)
	defer cancel()
	report.TotalTables += len(specs)
	inspectIntegrityTarget(ctx, integrityDatabaseTarget{db: db, label: label, specs: specs}, report)
}

func quoteIdentifierReadOnly(dialect, ident string) string {
	if dialect == "postgres" {
		return `"` + strings.ReplaceAll(ident, `"`, `""`) + `"`
	}
	return "`" + strings.ReplaceAll(ident, "`", "``") + "`"
}

func loadDatabaseTableColumnsReadOnly(db *gorm.DB, dialect string) (map[string]map[string]string, []string, error) {
	result := make(map[string]map[string]string)
	var engineIssues []string
	var columns []struct {
		TableName  string
		ColumnName string
		DataType   string
	}
	switch dialect {
	case "clickhouse":
		if err := db.Raw("SELECT table AS table_name, name AS column_name, type AS data_type FROM system.columns WHERE database = currentDatabase()").Scan(&columns).Error; err != nil {
			return nil, nil, err
		}
	case "mysql":
		var tables []struct {
			Name   string
			Engine sql.NullString
		}
		if err := db.Raw("SELECT TABLE_NAME AS name, ENGINE AS engine FROM information_schema.TABLES WHERE TABLE_SCHEMA = DATABASE() AND TABLE_TYPE = 'BASE TABLE'").Scan(&tables).Error; err != nil {
			return nil, nil, err
		}
		for _, table := range tables {
			result[strings.ToLower(table.Name)] = map[string]string{}
			if !table.Engine.Valid || table.Engine.String == "" {
				engineIssues = append(engineIssues, fmt.Sprintf("表 %s 存储引擎信息缺失", table.Name))
			}
		}
		if err := db.Raw("SELECT TABLE_NAME AS table_name, COLUMN_NAME AS column_name, COLUMN_TYPE AS data_type FROM information_schema.COLUMNS WHERE TABLE_SCHEMA = DATABASE()").Scan(&columns).Error; err != nil {
			return nil, engineIssues, err
		}
	case "postgres":
		if err := db.Raw("SELECT table_name, column_name, data_type FROM information_schema.columns WHERE table_schema = current_schema()").Scan(&columns).Error; err != nil {
			return nil, nil, err
		}
	case "sqlite":
		var tables []struct{ Name string }
		if err := db.Raw("SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%'").Scan(&tables).Error; err != nil {
			return nil, nil, err
		}
		for _, table := range tables {
			name := strings.ToLower(table.Name)
			result[name] = map[string]string{}
			var fields []struct {
				Name string
				Type string
			}
			if err := db.Raw("SELECT name, type FROM pragma_table_xinfo(?)", table.Name).Scan(&fields).Error; err != nil {
				return nil, nil, err
			}
			for _, field := range fields {
				result[name][strings.ToLower(field.Name)] = field.Type
			}
		}
		return result, nil, nil
	default:
		return nil, nil, fmt.Errorf("unsupported integrity dialect")
	}
	for _, column := range columns {
		name := strings.ToLower(column.TableName)
		if result[name] == nil {
			result[name] = map[string]string{}
		}
		result[name][strings.ToLower(column.ColumnName)] = column.DataType
	}
	return result, engineIssues, nil
}
