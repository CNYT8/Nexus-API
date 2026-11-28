package model

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/go-sql-driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func integrityQueryFailure(err error) string {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return "skipped"
	}
	var mysqlError *mysql.MySQLError
	if errors.As(err, &mysqlError) {
		switch mysqlError.Number {
		case 1044, 1045, 1142, 1143, 1227, 1370, 1235:
			return "unsupported"
		case 1317, 3024:
			return "skipped"
		}
	}
	var state interface{ SQLState() string }
	if errors.As(err, &state) {
		switch state.SQLState() {
		case "42501", "42883", "0A000":
			return "unsupported"
		case "57014":
			return "skipped"
		}
	}
	return "error"
}

func inspectIntegrityEngine(db *gorm.DB, emit func(DatabaseIntegrityCheck)) {
	if db.Statement.Context.Err() != nil {
		return
	}
	switch db.Dialector.Name() {
	case "sqlite":
		inspectSQLiteIntegrity(db, emit)
	case "mysql":
		inspectMySQLIntegrity(db, emit)
	case "postgres":
		inspectPostgresIntegrity(db, emit)
	case "clickhouse":
		inspectClickHouseIntegrity(db, emit)
	default:
		emit(DatabaseIntegrityCheck{Check: "physical", Status: "unsupported", Message: "当前数据库引擎没有已登记的存储检查"})
	}
}

func inspectSQLiteIntegrity(db *gorm.DB, emit func(DatabaseIntegrityCheck)) {
	rows, err := db.Raw("PRAGMA integrity_check(100)").Rows()
	if err != nil {
		emit(DatabaseIntegrityCheck{Check: "physical", Status: integrityQueryFailure(err), Message: "SQLite integrity_check 无法完成"})
		return
	}
	var failures, results int64
	for rows.Next() {
		var result string
		if err = rows.Scan(&result); err != nil {
			break
		}
		results++
		if !strings.EqualFold(strings.TrimSpace(result), "ok") {
			failures++
		}
	}
	if err == nil {
		err = rows.Err()
	}
	closeErr := rows.Close()
	if err != nil || closeErr != nil || results == 0 {
		emit(DatabaseIntegrityCheck{Check: "physical", Status: "error", Message: "SQLite integrity_check 结果读取未完成"})
	} else if failures > 0 {
		emit(DatabaseIntegrityCheck{Check: "physical", Status: "error", Count: failures, Message: "SQLite integrity_check 检出结构或页/索引异常；最多返回100项，原始页内容不写入日志"})
	} else {
		emit(DatabaseIntegrityCheck{Check: "physical", Status: "passed", Message: "SQLite integrity_check 已完成（包含页、索引和约束检查）"})
	}
	rows, err = db.Raw("PRAGMA foreign_key_check").Rows()
	if err != nil {
		emit(DatabaseIntegrityCheck{Check: "foreign_key_data", Status: integrityQueryFailure(err), Message: "SQLite 外键数据检查无法完成"})
		return
	}
	failures = 0
	for rows.Next() {
		var table, rowID, parent, key any
		if err = rows.Scan(&table, &rowID, &parent, &key); err != nil {
			break
		}
		failures++
	}
	if err == nil {
		err = rows.Err()
	}
	closeErr = rows.Close()
	if err != nil || closeErr != nil {
		emit(DatabaseIntegrityCheck{Check: "foreign_key_data", Status: "error", Message: "SQLite 外键数据检查结果读取未完成"})
	} else if failures > 0 {
		emit(DatabaseIntegrityCheck{Check: "foreign_key_data", Status: "error", Count: failures, Message: "SQLite 已声明外键存在引用异常"})
	} else {
		emit(DatabaseIntegrityCheck{Check: "foreign_key_data", Status: "passed", Message: "SQLite 已声明外键的数据检查通过；不代表未声明的业务引用"})
	}
}

func inspectMySQLIntegrity(db *gorm.DB, emit func(DatabaseIntegrityCheck)) {
	var tables []struct{ Name string }
	if err := db.Raw("SELECT TABLE_NAME AS name FROM information_schema.TABLES WHERE TABLE_SCHEMA = DATABASE() AND TABLE_TYPE = 'BASE TABLE' ORDER BY TABLE_NAME").Scan(&tables).Error; err != nil {
		emit(DatabaseIntegrityCheck{Check: "physical", Status: integrityQueryFailure(err), Message: "MySQL 表目录不可读，存储检查未完成"})
		return
	}
	for _, table := range tables {
		if db.Statement.Context.Err() != nil {
			return
		}
		var results []struct {
			MsgType string `gorm:"column:Msg_type"`
			MsgText string `gorm:"column:Msg_text"`
		}
		if err := db.Raw("CHECK TABLE " + quoteIdentifierReadOnly("mysql", table.Name)).Scan(&results).Error; err != nil {
			emit(DatabaseIntegrityCheck{Check: "physical", Table: table.Name, Status: integrityQueryFailure(err), Message: "MySQL CHECK TABLE 无法完成；未执行修复"})
			continue
		}
		ok, failed, notice, unsupported := false, false, false, false
		for _, result := range results {
			switch strings.ToLower(result.MsgType) {
			case "error":
				failed = true
			case "status":
				ok = ok || strings.EqualFold(strings.TrimSpace(result.MsgText), "OK")
				failed = failed || !strings.EqualFold(strings.TrimSpace(result.MsgText), "OK")
			case "note", "warning":
				notice = true
				unsupported = unsupported || strings.Contains(strings.ToLower(result.MsgText), "doesn't support") || strings.Contains(strings.ToLower(result.MsgText), "not support")
			default:
				notice = true
			}
		}
		status, message := "passed", "MySQL CHECK TABLE 返回明确 OK；检查深度由存储引擎决定"
		if notice {
			status, message = "warning", "MySQL CHECK TABLE 返回提示或警告；不能仅按 OK 忽略这些结果"
		}
		if failed {
			status, message = "error", "MySQL CHECK TABLE 报错或返回失败状态；原始引擎消息未写入报告"
		} else if unsupported {
			status, message = "unsupported", "此 MySQL 存储引擎不支持 CHECK TABLE"
		} else if !ok {
			status, message = "error", "MySQL CHECK TABLE 未返回明确 OK；原始引擎消息未写入报告"
		}
		emit(DatabaseIntegrityCheck{Check: "physical", Table: table.Name, Status: status, Message: message})
	}
	inspectMySQLIntegrityCharsets(db, emit)
	emit(DatabaseIntegrityCheck{Check: "physical_coverage", Status: "unsupported", Message: "MySQL CHECK TABLE 的覆盖由引擎决定；离线全文件校验、事务日志及备份校验未执行"})
}

func integrityChineseCharset(charset string) bool {
	switch strings.ToLower(charset) {
	case "utf8", "utf8mb3", "utf8mb4", "gbk", "gb18030", "big5":
		return true
	}
	return false
}

func inspectMySQLIntegrityCharsets(db *gorm.DB, emit func(DatabaseIntegrityCheck)) {
	var defaults []struct{ Charset string }
	if err := db.Raw("SELECT DEFAULT_CHARACTER_SET_NAME AS charset FROM information_schema.SCHEMATA WHERE SCHEMA_NAME = DATABASE()").Scan(&defaults).Error; err != nil {
		emit(DatabaseIntegrityCheck{Check: "charset", Status: integrityQueryFailure(err), Message: "无法读取 MySQL 数据库默认字符集"})
	} else if len(defaults) != 1 {
		emit(DatabaseIntegrityCheck{Check: "charset", Status: "unsupported", Message: "MySQL 数据库默认字符集目录未返回唯一可核验结果"})
	} else if !integrityChineseCharset(defaults[0].Charset) {
		emit(DatabaseIntegrityCheck{Check: "charset", Status: "error", Message: "MySQL 数据库默认字符集不支持中文"})
	}
	var columns []struct {
		TableName  string
		ColumnName string
		Charset    string
	}
	if err := db.Raw("SELECT TABLE_NAME AS table_name, COLUMN_NAME AS column_name, CHARACTER_SET_NAME AS charset FROM information_schema.COLUMNS WHERE TABLE_SCHEMA = DATABASE() AND CHARACTER_SET_NAME IS NOT NULL").Scan(&columns).Error; err != nil {
		emit(DatabaseIntegrityCheck{Check: "column_charset", Status: integrityQueryFailure(err), Message: "无法读取 MySQL 文本列字符集"})
		return
	}
	var limited int64
	for _, column := range columns {
		if !integrityChineseCharset(column.Charset) {
			limited++
			emit(DatabaseIntegrityCheck{Check: "column_charset", Table: column.TableName, Object: column.ColumnName, Status: "warning", Message: "文本列使用受限字符集；标识符/摘要列可能有意如此，中文内容列需要人工核实"})
		}
	}
	if limited == 0 {
		emit(DatabaseIntegrityCheck{Check: "column_charset", Status: "passed", Count: int64(len(columns)), Message: "已读取所有可见文本列字符集，均支持中文"})
	}
}

func inspectPostgresIntegrity(db *gorm.DB, emit func(DatabaseIntegrityCheck)) {
	var invalid []struct {
		TableName string
		Name      string
		Kind      string
	}
	err := db.Raw(`SELECT t.relname AS table_name, i.relname AS name, 'index' AS kind
FROM pg_index x JOIN pg_class t ON t.oid=x.indrelid JOIN pg_class i ON i.oid=x.indexrelid
JOIN pg_namespace n ON n.oid=t.relnamespace
WHERE n.nspname=current_schema() AND (NOT x.indisvalid OR NOT x.indisready OR NOT x.indislive)
UNION ALL
SELECT t.relname, c.conname, 'constraint' FROM pg_constraint c JOIN pg_class t ON t.oid=c.conrelid
JOIN pg_namespace n ON n.oid=t.relnamespace WHERE n.nspname=current_schema() AND NOT c.convalidated`).Scan(&invalid).Error
	if err != nil {
		emit(DatabaseIntegrityCheck{Check: "catalog_validity", Status: integrityQueryFailure(err), Message: "PostgreSQL 索引/约束状态目录不可读"})
	} else if len(invalid) == 0 {
		emit(DatabaseIntegrityCheck{Check: "catalog_validity", Status: "passed", Message: "当前 schema 的索引与约束目录标记有效"})
	} else {
		for _, item := range invalid {
			emit(DatabaseIntegrityCheck{Check: "catalog_validity", Table: item.TableName, Object: item.Name, Status: "error", Actual: item.Kind, Message: "PostgreSQL 对象未就绪、失效或约束尚未验证"})
		}
	}
	var extension []struct{ Namespace string }
	err = db.Raw("SELECT n.nspname AS namespace FROM pg_extension e JOIN pg_namespace n ON n.oid=e.extnamespace WHERE e.extname='amcheck'").Scan(&extension).Error
	if err != nil || len(extension) != 1 {
		emit(DatabaseIntegrityCheck{Check: "btree_storage", Status: "unsupported", Message: "amcheck 扩展不可用；未安装扩展，未验证 PostgreSQL B-tree 存储页"})
	} else {
		var indexes []struct {
			TableName string
			Name      string
			Namespace string
		}
		err = db.Raw(`SELECT t.relname AS table_name, i.relname AS name, n.nspname AS namespace
FROM pg_index x JOIN pg_class t ON t.oid=x.indrelid JOIN pg_class i ON i.oid=x.indexrelid
JOIN pg_namespace n ON n.oid=t.relnamespace JOIN pg_am a ON a.oid=i.relam
WHERE n.nspname=current_schema() AND a.amname='btree' AND i.relkind='i'
AND x.indisvalid AND x.indisready AND x.indislive ORDER BY i.relname`).Scan(&indexes).Error
		if err != nil {
			emit(DatabaseIntegrityCheck{Check: "btree_storage", Status: integrityQueryFailure(err), Message: "无法枚举 PostgreSQL B-tree 存储索引"})
		} else {
			for _, index := range indexes {
				if db.Statement.Context.Err() != nil {
					return
				}
				name := quoteIdentifierReadOnly("postgres", index.Namespace) + "." + quoteIdentifierReadOnly("postgres", index.Name)
				query := "SELECT " + quoteIdentifierReadOnly("postgres", extension[0].Namespace) + ".bt_index_check(?::regclass)"
				var ignored any
				err := db.Raw(query, name).Row().Scan(&ignored)
				if err != nil {
					emit(DatabaseIntegrityCheck{Check: "btree_storage", Table: index.TableName, Object: index.Name, Status: integrityQueryFailure(err), Message: "amcheck 索引检查失败或权限不足；未执行修复"})
				} else {
					emit(DatabaseIntegrityCheck{Check: "btree_storage", Table: index.TableName, Object: index.Name, Status: "passed", Message: "amcheck bt_index_check 已完成"})
				}
			}
		}
	}
	emit(DatabaseIntegrityCheck{Check: "physical_coverage", Status: "unsupported", Message: "PostgreSQL 堆页、TOAST、非 B-tree 索引、WAL 及离线页校验未覆盖；目录有效不等价于物理完整"})
}

func inspectClickHouseIntegrity(db *gorm.DB, emit func(DatabaseIntegrityCheck)) {
	binding, _, err := validateClickHouseLogsReadOnly(db)
	if err != nil {
		emit(DatabaseIntegrityCheck{Check: "clickhouse_layout", Table: "logs", Status: integrityQueryFailure(err), Message: "ClickHouse 日志引擎、Atomic UUID 或字段类型未满足已登记结构"})
		return
	}
	emit(DatabaseIntegrityCheck{Check: "clickhouse_layout", Table: "logs", Status: "passed", Message: "日志使用 MergeTree、稳定 Atomic UUID 和已登记字段类型"})
	var results []struct{ Result uint8 }
	if err := db.Raw("CHECK TABLE logs SETTINGS check_query_single_value_result = 1").Scan(&results).Error; err != nil {
		emit(DatabaseIntegrityCheck{Check: "physical", Table: "logs", Status: integrityQueryFailure(err), Message: "ClickHouse parts/checksum 检查未完成"})
	} else {
		valid := len(results) > 0
		for _, result := range results {
			valid = valid && result.Result == 1
		}
		if valid {
			emit(DatabaseIntegrityCheck{Check: "physical", Table: "logs", Status: "passed", Message: "ClickHouse CHECK TABLE 返回成功（当前可见数据 parts/checksum）"})
		} else {
			emit(DatabaseIntegrityCheck{Check: "physical", Table: "logs", Status: "error", Message: "ClickHouse CHECK TABLE 报错或未返回明确成功"})
		}
	}
	var stats struct {
		MaxID   int64
		Invalid uint64
		Total   uint64
		Unique  uint64 `gorm:"column:unique_ids"`
	}
	err = db.Raw("SELECT max(id) AS max_id, countIf(id <= 0) AS invalid, count() AS total, uniqExact(id) AS unique_ids FROM logs SETTINGS max_memory_usage = 67108864, max_threads = 1").Scan(&stats).Error
	if err != nil {
		emit(DatabaseIntegrityCheck{Check: "log_ids", Table: "logs", Status: "skipped", Message: "ClickHouse 日志 ID 全量统计未完成（受超时、权限及64MiB内存上限约束）"})
		return
	}
	if stats.Invalid > 0 || stats.Total != stats.Unique {
		emit(DatabaseIntegrityCheck{Check: "log_ids", Table: "logs", Status: "error", Message: "ClickHouse 存在非正数或重复日志 ID"})
	} else {
		emit(DatabaseIntegrityCheck{Check: "log_ids", Table: "logs", Status: "passed", Message: fmt.Sprintf("已检查 %d 条日志的 ID 正值与唯一性", stats.Total)})
	}
	if LogMetaDB == nil {
		emit(DatabaseIntegrityCheck{Check: "log_id_sequence", Status: "skipped", Message: "日志辅助关系库不可用，ID 序列绑定未验证"})
		return
	}
	var sequence LogIDSequence
	// Read the committed allocator after observing log IDs: normal allocations
	// commit before inserts. Gaps are legitimate and are never flagged as waste.
	meta := LogMetaDB.Session(&gorm.Session{Logger: logger.Default.LogMode(logger.Silent)}).WithContext(db.Statement.Context)
	if err := meta.First(&sequence, 1).Error; err != nil {
		emit(DatabaseIntegrityCheck{Check: "log_id_sequence", Status: integrityQueryFailure(err), Message: "日志 ID 分配器不可读或缺失"})
	} else if sequence.Binding != binding || sequence.LastID < stats.MaxID || sequence.LastID < 0 || sequence.LastID >= maxLogID || sequence.Revision < 0 {
		emit(DatabaseIntegrityCheck{Check: "log_id_sequence", Status: "error", Message: "日志 ID 序列的绑定、上界或版本状态异常"})
	} else {
		emit(DatabaseIntegrityCheck{Check: "log_id_sequence", Status: "passed", Message: "日志 ID 序列绑定与已观察 ID 上界一致；允许失败插入留下的合法间隙"})
	}
	emit(DatabaseIntegrityCheck{Check: "physical_coverage", Status: "unsupported", Message: "ClickHouse 检查限于当前可见 parts，不覆盖 detached parts、远端备份与跨库原子快照"})
}
