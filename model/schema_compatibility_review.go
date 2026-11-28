package model

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

// PreservedTaskPluginRevision is a READ-ONLY upstream representation, not a
// runnable Nexus TaskPlugin/ScriptPlugin. Exporting it never enables execution.
// Source is available to an explicit review caller, never to integrity logs.
type PreservedTaskPluginRevision struct {
	ID         int64
	Key        string
	Version    string
	APIVersion int
	Source     string
	SourceHash string
	Enabled    bool
	Active     bool
	CreatedAt  int64
}

// ReadPreservedTaskPluginForReview provides an explicit offline/admin porting
// path. Keep the original revision, verify SourceHash/API version, port the
// source through the normal ScriptPlugin validation, then explicitly bind the
// reviewed new revision. Do not map upstream IDs to declarative billing IDs.
func ReadPreservedTaskPluginForReview(db *gorm.DB, id int64) (*PreservedTaskPluginRevision, error) {
	var receipt SchemaCompatibilityMigration
	if err := db.Where("source = ? AND layout = ? AND completed_at > 0", "task_plugins", compatibilityUpstream).First(&receipt).Error; err != nil {
		return nil, err
	}
	var revision PreservedTaskPluginRevision
	quotedKey := quoteIdentifierReadOnly(db.Dialector.Name(), "key")
	err := db.Table("task_plugins").Select("id, "+quotedKey+", version, api_version, source, source_hash, enabled, active, created_at").Where("id = ?", id).Take(&revision).Error
	return &revision, err
}

func inspectCompatibilityArchives(db *gorm.DB, label string, actual map[string]map[string]string, expected map[string]struct{}, report *DatabaseIntegrityReport, addInfo, addIssue, addWarning func(string)) {
	if _, ready := integrityBusinessTable(db, &SchemaCompatibilityMigration{}, []string{"source", "destination", "layout", "disposition", "copied_rows", "completed_at"}); !ready {
		report.interrupted = true
		report.addCheck(DatabaseIntegrityCheck{Check: "archive.scan", Database: label, Status: "skipped", Message: "兼容迁移凭据表不可读取；归档检查未完成"})
		return
	}
	for _, spec := range compatibilitySpecs() {
		if integrityDataContext(db).Err() != nil {
			report.interrupted = true
			report.addCheck(DatabaseIntegrityCheck{Check: "archive.scan", Database: label, Status: "skipped", Message: "归档检查被取消或达到时限；剩余归档未检查"})
			return
		}
		var receipt SchemaCompatibilityMigration
		if err := db.Where("source = ?", spec.Source).First(&receipt).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				addIssue(fmt.Sprintf("%s: 兼容迁移 %s 缺少完成凭据", label, spec.Source))
			} else {
				report.interrupted = true
				report.addCheck(DatabaseIntegrityCheck{Check: "archive.scan", Database: label, Table: spec.Source, Status: "skipped", Message: "兼容迁移凭据读取未完成；详情已隐藏"})
			}
			continue
		}
		layout, err := classifyCompatibilityTable(db, spec)
		if err != nil || integrityDataContext(db).Err() != nil {
			report.interrupted = true
			report.addCheck(DatabaseIntegrityCheck{Check: "archive.scan", Database: label, Table: spec.Source, Status: "skipped", Message: "归档布局无法可靠核对；检查未完成（详情已隐藏）"})
			continue
		}
		current, err := compatibilitySchema(db, spec.Model)
		if err != nil {
			report.interrupted = true
			report.addCheck(DatabaseIntegrityCheck{Check: "archive.scan", Database: label, Table: spec.Source, Status: "skipped", Message: "无法载入归档目标模型；检查未完成"})
			continue
		}
		_, destinationExists := actual[strings.ToLower(current.Table)]
		if receipt.Source != spec.Source || receipt.Destination != current.Table || receipt.Layout != layout || receipt.CompletedAt <= 0 || receipt.CopiedRows < 0 || receipt.Disposition != compatibilityDisposition(layout) || !destinationExists {
			addIssue(fmt.Sprintf("%s: 兼容归档 %s 与迁移凭据或目标目录不符（详情已隐藏）", label, spec.Source))
			continue
		}
		if _, exists := actual[spec.Source]; !exists {
			continue
		}
		expected[spec.Source] = struct{}{}
		report.TotalTables++
		report.CheckedTables++
		archiveComplete := true
		inspectIntegrityArchiveData(db, spec, layout, func(check DatabaseIntegrityCheck) {
			check.Database = label
			if check.Status == "skipped" {
				archiveComplete = false
				report.interrupted = true
			}
			report.addCheck(check)
		})
		if !archiveComplete {
			continue
		}
		if integrityDataContext(db).Err() != nil {
			return
		}
		// Receipt contents are validated above, but never print persisted strings.
		addInfo(fmt.Sprintf("%s: 已登记兼容归档 %s，首次继承=%d 行；当前目标可合法变化，不以首次复制数量或当前目标内容推断归档被篡改", label, spec.Source, receipt.CopiedRows))
		if layout != compatibilityUpstream {
			continue
		}
		switch spec.Source {
		case "task_plugins":
			if !inspectPreservedTaskPlugins(db, label, addIssue, addWarning) {
				report.interrupted = true
				report.addCheck(DatabaseIntegrityCheck{Check: "archive.bindings", Database: label, Table: "channels", Status: "skipped", Message: "上游插件渠道绑定读取未完成；详情已隐藏"})
			}
		case "system_tasks":
			addWarning(label + ": 上游 system_tasks 的 payload/state/result 已只读检查；不执行 pending/running 历史任务，请审阅后通过 Nexus 维护接口重新发起")
		default:
			addWarning(label + ": 上游 " + spec.Source + " 保留为历史凭据；旧会话需重新登录、认证流程需重启、PAT 需重新签发")
		}
	}
}

// Read every column of every archive row, even unknown extension columns. Known
// frozen columns receive native SQL decoding; JSON/source checks are memory-only.
// Do not compare archives against mutable destination rows or replay old state.
func inspectIntegrityArchiveData(db *gorm.DB, spec compatibilitySpec, layout string, emit func(DatabaseIntegrityCheck)) {
	check := DatabaseIntegrityCheck{Check: "archive.scan", Table: spec.Source, Status: "passed", Expected: "归档所有列、所有行可读取，已登记内容规则有效"}
	var contract *schema.Schema
	if layout == compatibilityNexus {
		live, err := compatibilitySchema(db, spec.Model)
		if err == nil {
			contract, err = compatibilityV1Schema(live.Table)
		}
		if err != nil {
			check.Status, check.Message = "error", "无法载入已冻结归档布局"
			emit(check)
			return
		}
	}
	rows, err := db.Raw("SELECT * FROM " + quoteIdentifierReadOnly(db.Dialector.Name(), spec.Source)).Rows()
	if err != nil {
		check.Status, check.Message = "skipped", "无法开始读取归档；检查未完成（详情已隐藏）"
		emit(check)
		return
	}
	columns, err := rows.Columns()
	if err != nil {
		_ = rows.Close()
		check.Status, check.Message = "skipped", "无法读取归档列；检查未完成（详情已隐藏）"
		emit(check)
		return
	}
	counts := integrityDataCounts{}
	ctx := integrityDataContext(db)
	for rows.Next() {
		if ctx.Err() != nil {
			break
		}
		check.RowsChecked++
		destinations := make([]interface{}, len(columns))
		for i, name := range columns {
			name = strings.ToLower(name)
			var kind schema.DataType
			if contract != nil && contract.FieldsByDBName[name] != nil {
				kind = contract.FieldsByDBName[name].DataType
			} else if layout == compatibilityUpstream {
				kind = integrityUpstreamArchiveType(spec.Source, name)
			}
			switch kind {
			case schema.Int:
				destinations[i] = new(sql.NullInt64)
			case schema.Bool:
				destinations[i] = new(sql.NullBool)
			case schema.String:
				destinations[i] = new(sql.NullString)
			default:
				destinations[i] = new(interface{})
			}
		}
		if rows.Scan(destinations...) != nil {
			if ctx.Err() != nil {
				break
			}
			check.Count++
			continue
		}
		values := make(map[string]string, len(columns))
		for i, name := range columns {
			switch value := destinations[i].(type) {
			case *sql.NullString:
				if value.Valid {
					values[strings.ToLower(name)] = value.String
				}
			case *interface{}:
				if text, ok := integrityDataText(*value); ok {
					values[strings.ToLower(name)] = text
				}
			}
		}
		var jsonColumns []string
		if layout == compatibilityUpstream && spec.Source == "system_tasks" {
			jsonColumns = []string{"payload", "state", "result"}
		} else if layout == compatibilityNexus && spec.Source == "task_plugins" {
			jsonColumns = []string{"schema"}
		} else if layout == compatibilityNexus && spec.Source == "user_access_tokens" {
			jsonColumns = []string{"scopes"}
		}
		for _, name := range jsonColumns {
			if text := values[name]; strings.TrimSpace(text) != "" && !json.Valid([]byte(text)) {
				counts["json."+name]++
			}
		}
		if spec.Source == "task_plugins" {
			if layout == compatibilityUpstream {
				if !integritySourceHashMatches(values["source"], values["source_hash"]) {
					counts["script.source_digest"]++
				}
				if len(values["source"]) > 1<<20 {
					counts["limit.script.syntax"]++
				} else if ctx.Err() == nil && !integrityCompileScript(values["source"]) {
					counts["script.syntax"]++
				}
			} else {
				plugin := &TaskPlugin{Name: values["name"], Version: values["version"], Schema: values["schema"], Expression: values["expression"]}
				if ctx.Err() == nil && !integrityValidateTaskPluginContent(plugin) {
					counts["expression.task_usage"]++
				}
			}
		}
	}
	iterationErr, closeErr := rows.Err(), rows.Close()
	if check.Count > 0 {
		check.Status, check.Message = "error", "归档存在无法解码的记录（字段内容已隐藏）"
	}
	if iterationErr != nil || closeErr != nil {
		check.Status, check.Message = "skipped", "归档游标读取或关闭未完成（详情已隐藏）"
	}
	if ctx.Err() != nil {
		check.Status, check.Message = "skipped", "归档扫描被取消或达到时限；未完成全表检查"
	}
	emit(check)
	if check.Status == "skipped" && check.Count > 0 {
		emit(DatabaseIntegrityCheck{Check: "archive.decode", Table: spec.Source, Status: "error", Count: check.Count, RowsChecked: check.RowsChecked, Message: "中断前已发现无法解码的归档记录；内容已隐藏"})
	}
	objects := make([]string, 0, len(counts))
	for object := range counts {
		objects = append(objects, object)
	}
	sort.Strings(objects)
	contentSkipped := false
	for _, object := range objects {
		content := DatabaseIntegrityCheck{Check: "archive.content", Table: spec.Source, Object: object, Status: "error", Count: counts[object], RowsChecked: check.RowsChecked, Message: "归档内容规则失败；不输出源码、摘要、凭据或解析器错误"}
		if strings.HasPrefix(object, "limit.") {
			content.Status, content.Message = "skipped", "归档内容超出内存语法检查资源限制；未确认其语法有效性"
			contentSkipped = true
		}
		emit(content)
	}
	if check.Status == "skipped" || contentSkipped {
		emit(DatabaseIntegrityCheck{Check: "archive.coverage", Table: spec.Source, Status: "skipped", RowsChecked: check.RowsChecked, Message: "归档内容检查未完成，覆盖范围无法完整确认"})
	} else {
		emit(DatabaseIntegrityCheck{Check: "archive.coverage", Table: spec.Source, Status: "unsupported", Message: "归档扩展列已完整读取，但未知扩展语义、历史凭据可用性及跨实现脚本运行语义未验证；未执行任何归档内容"})
	}
}

func integrityUpstreamArchiveType(table, column string) schema.DataType {
	if table == "task_plugins" {
		switch column {
		case "id", "api_version", "created_at":
			return schema.Int
		case "enabled", "active":
			return schema.Bool
		case "key", "version", "source", "source_hash":
			return schema.String
		}
	}
	if table == "system_tasks" {
		switch column {
		case "id":
			return schema.Int
		case "task_id", "type", "status", "payload", "state", "result", "locked_by":
			return schema.String
		}
	}
	// Upstream authentication timestamps can be SQL time or integer; preserve
	// the native value rather than imposing Nexus's incompatible representation.
	if column == "id" || column == "user_id" || column == "version" || column == "user_auth_version" {
		return schema.Int
	}
	return ""
}

func inspectPreservedTaskPlugins(db *gorm.DB, label string, addIssue, addWarning func(string)) bool {
	addWarning(label + ": 上游可执行插件 task_plugins 已逐行只读检查；不会转为声明式计费策略或自动启用。审阅路径：ReadPreservedTaskPluginForReview 按原 ID 导出 source/source_hash/API 版本，经现有 ScriptPlugin 校验后显式绑定。渠道设置与任务历史快照不修改。")
	if _, ready := integrityBusinessTable(db, &Channel{}, []string{"id", "setting"}); !ready {
		return false
	}
	complete := true
	var after, bound, invalid int
	for {
		var channels []struct {
			ID      int
			Setting string
		}
		if err := db.Table("channels").Select("id, setting").Where("id > ? AND setting IS NOT NULL", after).Order("id").Limit(256).Find(&channels).Error; err != nil {
			complete = false
			break
		}
		for _, channel := range channels {
			after = channel.ID
			if strings.TrimSpace(channel.Setting) == "" {
				continue
			}
			var setting struct {
				Key  string   `json:"task_plugin_key"`
				Keys []string `json:"task_extend_plugin_keys"`
			}
			if !json.Valid([]byte(channel.Setting)) || json.Unmarshal([]byte(channel.Setting), &setting) != nil {
				invalid++
				continue
			}
			if setting.Key != "" || len(setting.Keys) != 0 {
				bound++
			}
		}
		if len(channels) < 256 {
			break
		}
	}
	if invalid > 0 {
		addIssue(fmt.Sprintf("%s: %d 个渠道的设置无法解码；内容已隐藏", label, invalid))
	}
	if bound > 0 {
		addWarning(fmt.Sprintf("%s: %d 个渠道保留上游插件绑定，尚未映射为 Nexus 可执行插件绑定；插件键未写入日志", label, bound))
	}
	return complete && integrityDataContext(db).Err() == nil
}
