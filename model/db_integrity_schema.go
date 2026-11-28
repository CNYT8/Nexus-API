package model

import (
	"database/sql"
	"fmt"
	"math/big"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	"gorm.io/gorm/schema"
)

// Metadata and errors can contain defaults, credentials or SQL literals. Never
// include raw errors, defaults, CHECK expressions or object DDL in the report.
type integrityColumn struct {
	Name      string
	Type      string
	Nullable  bool
	Default   sql.NullString
	Length    sql.NullInt64
	Precision sql.NullInt64
	Scale     sql.NullInt64
	Primary   int
	Generated bool
}

func inspectIntegritySchema(db *gorm.DB, s *schema.Schema, emit func(DatabaseIntegrityCheck)) {
	if emit == nil {
		return
	}
	if db == nil || db.Dialector == nil || s == nil {
		emit(DatabaseIntegrityCheck{Check: "columns", Status: "unsupported", Message: "缺少数据库或模型元数据，无法核验结构"})
		return
	}
	// Also suppress the driver's SQL logger: a failed metadata query must not
	// accidentally log a database-provided default or connection error.
	db = db.Session(&gorm.Session{Logger: logger.Default.LogMode(logger.Silent)})
	dialect := db.Dialector.Name()
	if dialect != "sqlite" && dialect != "mysql" && dialect != "postgres" {
		emit(DatabaseIntegrityCheck{Check: "schema", Table: s.Table, Status: "unsupported", Message: "当前方言不支持关系库结构元数据核验"})
		return
	}
	columns, err := integrityColumns(db, s.Table)
	if err != nil || len(columns) == 0 {
		emit(DatabaseIntegrityCheck{Check: "columns", Table: s.Table, Status: "unsupported", Message: "字段目录不可读或不可见，无法区分权限限制与并发结构变化"})
	} else {
		for _, field := range s.Fields {
			if field.DBName == "" || field.IgnoreMigration {
				continue
			}
			column, exists := columns[field.DBName]
			if !exists {
				emit(DatabaseIntegrityCheck{Check: "columns", Table: s.Table, Object: field.DBName, Status: "error", Expected: "present", Actual: "missing", Message: "缺少模型使用的字段"})
				continue
			}
			// DataTypeOf, unlike FullDataTypeOf, never embeds default values.
			// SQLite includes PRIMARY KEY in auto-increment type declarations.
			definition := *field
			definition.AutoIncrement = false
			want := db.Dialector.DataTypeOf(&definition)
			status := integrityTypeStatus(dialect, want, column.Type)
			emit(DatabaseIntegrityCheck{Check: "column_type", Table: s.Table, Object: field.DBName, Status: status, Expected: integrityTypeLabel(want), Actual: integrityTypeLabel(column.Type), Message: integrityComparisonMessage(status, "字段类型")})
			integrityInspectColumnAttributes(dialect, s.Table, field, want, column, emit)
			// This field has an explicit historical expansion: a VARCHAR can
			// truncate long model lists even when generic affinity looks valid.
			if s.Table == "tokens" && field.DBName == "model_limits" {
				family, _, _, _ := integrityTypeParts(column.Type)
				status := "error"
				switch family {
				case "text", "clob", "mediumtext", "longtext":
					status = "passed"
				case "varchar", "char":
					if dialect == "sqlite" {
						// The historical SQLite migration deliberately preserves
						// these unbounded TEXT-affinity declarations.
						status = "warning"
					}
				case "":
					status = "unsupported"
				}
				emit(DatabaseIntegrityCheck{Check: "model_limits_storage", Table: s.Table, Object: field.DBName, Status: status, Expected: "text/clob", Actual: integrityTypeLabel(column.Type), Message: integrityComparisonMessage(status, "长模型清单文本存储")})
			}
		}
		var extras []string
		for name := range columns {
			if _, exists := s.FieldsByDBName[name]; !exists {
				extras = append(extras, name)
			}
		}
		sort.Strings(extras)
		for _, name := range extras {
			emit(DatabaseIntegrityCheck{Check: "columns", Table: s.Table, Object: name, Status: "warning", Message: "存在本版本未使用的历史或扩展字段；保留且不执行修复"})
		}
	}
	indexes, indexErr := integrityIndexes(db, s.Table)
	if indexErr != nil {
		emit(DatabaseIntegrityCheck{Check: "indexes", Table: s.Table, Status: "unsupported", Message: "索引定义元数据读取失败，无法核验唯一性和列顺序"})
	}
	if err == nil && len(columns) > 0 {
		integrityInspectPrimary(db, s, columns, indexes, indexErr == nil, emit)
	}
	if indexErr == nil {
		integrityInspectIndexes(db, s, indexes, emit)
	}
	integrityInspectConstraints(db, s, emit)
}

func integrityColumns(db *gorm.DB, table string) (map[string]integrityColumn, error) {
	var rows []integrityColumn
	var err error
	switch db.Dialector.Name() {
	case "sqlite":
		err = db.Raw(`SELECT name, type, NOT "notnull" AS nullable, dflt_value AS "default", pk AS "primary", hidden <> 0 AS generated FROM pragma_table_xinfo(?)`, table).Scan(&rows).Error
	case "mysql":
		err = db.Raw(`SELECT COLUMN_NAME AS name, COLUMN_TYPE AS type, IS_NULLABLE = 'YES' AS nullable, COLUMN_DEFAULT AS 'default', CHARACTER_MAXIMUM_LENGTH AS length, NUMERIC_PRECISION AS 'precision', NUMERIC_SCALE AS scale, EXTRA LIKE '%GENERATED%' AND EXTRA NOT LIKE '%DEFAULT_GENERATED%' AS generated FROM information_schema.COLUMNS WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = ? ORDER BY ORDINAL_POSITION`, table).Scan(&rows).Error
	case "postgres":
		err = db.Raw(`SELECT a.attname AS name, pg_catalog.format_type(a.atttypid, a.atttypmod) AS type, NOT a.attnotnull AS nullable, pg_get_expr(d.adbin, d.adrelid) AS "default", c.character_maximum_length AS length, c.numeric_precision AS precision, c.numeric_scale AS scale, COALESCE(to_jsonb(a)->>'attgenerated', '') <> '' AS generated FROM pg_catalog.pg_attribute a JOIN pg_catalog.pg_class t ON t.oid = a.attrelid JOIN pg_catalog.pg_namespace n ON n.oid = t.relnamespace LEFT JOIN pg_catalog.pg_attrdef d ON d.adrelid = a.attrelid AND d.adnum = a.attnum LEFT JOIN information_schema.columns c ON c.table_schema = n.nspname AND c.table_name = t.relname AND c.column_name = a.attname WHERE a.attrelid = to_regclass(?) AND a.attnum > 0 AND NOT a.attisdropped ORDER BY a.attnum`, quoteIdentifierReadOnly("postgres", table)).Scan(&rows).Error
	}
	if err != nil {
		return nil, err
	}
	columns := make(map[string]integrityColumn, len(rows))
	for _, column := range rows {
		columns[column.Name] = column
	}
	return columns, nil
}

func integrityComparisonMessage(status, label string) string {
	switch status {
	case "passed":
		return label + "与模型兼容"
	case "warning":
		return label + "存在可兼容的历史差异；保留现状"
	case "error":
		return label + "与模型要求不兼容；只报告，不执行修复"
	case "skipped":
		return label + "未由当前模型或迁移配置要求，已明确跳过"
	default:
		return label + "缺少可确定比较的元数据或语义，未判定为通过"
	}
}

// Limit public type descriptions to a known family, not arbitrary database DDL.
func integrityTypeLabel(value string) string {
	family, _, _, _ := integrityTypeParts(value)
	if family == "" {
		return "unrecognized"
	}
	return family
}

func integrityTypeParts(value string) (family string, size, scale int64, unsigned bool) {
	v := strings.ToLower(strings.TrimSpace(value))
	v = strings.TrimSpace(strings.TrimSuffix(v, " auto_increment"))
	v = strings.TrimSpace(strings.TrimSuffix(v, " null"))
	unsigned = strings.Contains(v, "unsigned")
	size, scale = -1, -1
	if start := strings.IndexByte(v, '('); start >= 0 {
		if end := strings.IndexByte(v[start:], ')'); end > 0 {
			args := strings.Split(v[start+1:start+end], ",")
			if n, err := strconv.ParseInt(strings.TrimSpace(args[0]), 10, 64); err == nil {
				size = n
			}
			if len(args) == 2 {
				if n, err := strconv.ParseInt(strings.TrimSpace(args[1]), 10, 64); err == nil {
					scale = n
				}
			}
			v = v[:start] + v[start+end+1:]
		}
	}
	v = strings.Join(strings.Fields(strings.ReplaceAll(v, "unsigned", "")), " ")
	switch v {
	case "tinyint":
		family = "tinyint"
	case "smallint", "int2", "smallserial", "serial2":
		family = "smallint"
	case "mediumint":
		family = "mediumint"
	case "int", "integer", "int4", "serial", "serial4":
		family = "integer"
	case "bigint", "int8", "bigserial", "serial8":
		family = "bigint"
	case "varchar", "character varying", "nvarchar":
		family = "varchar"
	case "char", "character", "nchar":
		family = "char"
	case "text", "clob", "tinytext", "mediumtext", "longtext":
		family = v
	case "numeric", "decimal":
		family = "decimal"
	case "float", "float4", "real":
		family = "real"
	case "double", "double precision", "float8":
		family = "double"
	case "bool", "boolean":
		family = "boolean"
	case "blob", "bytea", "tinyblob", "mediumblob", "longblob", "binary", "varbinary":
		family = v
	case "timestamp", "timestamp without time zone":
		family = "timestamp"
	case "timestamptz", "timestamp with time zone":
		family = "timestamptz"
	case "datetime", "date", "time", "json", "jsonb", "uuid":
		family = v
	}
	return
}

func integrityTypeStatus(dialect, expected, actual string) string {
	want, _, _, wu := integrityTypeParts(expected)
	got, _, _, gu := integrityTypeParts(actual)
	if want == "" || got == "" {
		return "unsupported"
	}
	if dialect == "sqlite" {
		// SQLite lengths and decimal declarations are affinities, not enforced
		// limits. Do not promise fixed precision merely because NUMERIC matches.
		if want == "decimal" || got == "decimal" {
			wantAffinity, gotAffinity := integritySQLiteAffinity(expected), integritySQLiteAffinity(actual)
			if wantAffinity != gotAffinity {
				if want == "decimal" && (gotAffinity == "integer" || gotAffinity == "real") {
					return "warning"
				}
				return "error"
			}
			return "unsupported"
		}
		if integritySQLiteAffinity(expected) == integritySQLiteAffinity(actual) {
			return "passed"
		}
		return "error"
	}
	if dialect == "mysql" && ((want == "boolean" && got == "tinyint") || (want == "tinyint" && got == "boolean")) {
		return "passed"
	}
	if wu != gu {
		return "error"
	}
	if want == got {
		return "passed"
	}
	integers := map[string]int{"tinyint": 8, "smallint": 16, "mediumint": 24, "integer": 32, "bigint": 64}
	if integers[want] > 0 && integers[got] > 0 {
		if integers[got] > integers[want] {
			return "warning"
		}
		return "error"
	}
	if want == "real" && got == "double" {
		return "warning"
	}
	if want == "varchar" && (got == "text" || got == "mediumtext" || got == "longtext") && dialect == "postgres" {
		return "warning"
	}
	if dialect == "mysql" {
		texts := map[string]int{"tinytext": 1, "text": 2, "mediumtext": 3, "longtext": 4}
		if texts[want] > 0 && texts[got] > 0 {
			if texts[got] > texts[want] {
				return "warning"
			}
			return "error"
		}
	}
	// Temporal/JSON/collation conversions are not demonstrably incompatible
	// merely because two server aliases differ; never guess those semantics.
	if strings.Contains(want, "time") || strings.Contains(got, "time") || want == "json" || want == "jsonb" || got == "json" || got == "jsonb" {
		return "unsupported"
	}
	return "error"
}

func integritySQLiteAffinity(value string) string {
	v := strings.ToUpper(value)
	switch {
	case strings.Contains(v, "INT"):
		return "integer"
	case strings.Contains(v, "CHAR") || strings.Contains(v, "CLOB") || strings.Contains(v, "TEXT"):
		return "text"
	case strings.Contains(v, "BLOB") || v == "":
		return "blob"
	case strings.Contains(v, "REAL") || strings.Contains(v, "FLOA") || strings.Contains(v, "DOUB"):
		return "real"
	default:
		return "numeric"
	}
}

func integrityInspectColumnAttributes(dialect, table string, field *schema.Field, wantType string, column integrityColumn, emit func(DatabaseIntegrityCheck)) {
	output := func(check, status, expected, actual, label string) {
		emit(DatabaseIntegrityCheck{Check: check, Table: table, Object: field.DBName, Status: status, Expected: expected, Actual: actual, Message: integrityComparisonMessage(status, label)})
	}
	// A non-pointer Go field is not an SQL NOT NULL declaration. Only model
	// tags request nullability; PK semantics are checked independently below.
	nullStatus := "passed"
	if field.NotNull && column.Nullable {
		if !(dialect == "sqlite" && field.PrimaryKey && column.Primary > 0 && strings.EqualFold(strings.TrimSpace(column.Type), "integer")) {
			nullStatus = "error"
		}
	} else if !field.NotNull && !field.PrimaryKey && !column.Nullable {
		nullStatus = "warning"
	}
	output("column_nullability", nullStatus, fmt.Sprintf("explicit_not_null=%t", field.NotNull), fmt.Sprintf("nullable=%t", column.Nullable), "字段可空性")
	if column.Generated {
		output("column_generated", "unsupported", "model column", "generated", "生成字段表达式")
	}
	wantFamily, wantSize, wantScale, _ := integrityTypeParts(wantType)
	gotFamily, gotSize, gotScale, _ := integrityTypeParts(column.Type)
	if column.Length.Valid {
		gotSize = column.Length.Int64
	}
	if wantFamily == "varchar" || wantFamily == "char" || wantFamily == "varbinary" || wantFamily == "binary" {
		status := "unsupported"
		if dialect != "sqlite" && wantSize > 0 {
			if dialect == "postgres" && gotFamily == "text" {
				status = "warning"
			} else if gotSize > 0 {
				status = integrityCapacityStatus(wantSize, gotSize)
			}
		}
		output("column_length", status, fmt.Sprint(wantSize), fmt.Sprint(gotSize), "字段长度")
	}
	if wantFamily == "decimal" {
		if column.Precision.Valid {
			gotSize = column.Precision.Int64
		}
		if column.Scale.Valid {
			gotScale = column.Scale.Int64
		}
		status := integrityDecimalStatus(wantSize, wantScale, gotSize, gotScale)
		if dialect == "sqlite" || gotFamily != "decimal" {
			status = "unsupported"
		}
		output("column_precision", status, fmt.Sprintf("%d,%d", wantSize, wantScale), fmt.Sprintf("%d,%d", gotSize, gotScale), "定点整数位与小数位")
	} else if (strings.Contains(wantFamily, "time") || wantFamily == "real" || wantFamily == "double") && wantSize >= 0 {
		output("column_precision", "unsupported", "declared", "not compared", "浮点或时间精度")
	}
	_, explicitDefault := field.TagSettings["DEFAULT"]
	if explicitDefault && field.DefaultValue != "(-)" {
		status := integrityColumnDefaultStatus(dialect, table, field, column)
		output("column_default", status, "model default (redacted)", fmt.Sprintf("present=%t", column.Default.Valid), "字段默认值（内容不输出）")
	} else if column.Default.Valid && !field.AutoIncrement && !field.PrimaryKey {
		output("column_default", "warning", "no explicit model default", "present (redacted)", "历史默认值")
	} else {
		output("column_default", "skipped", "no explicit comparable default", "not required", "未声明可比较默认值")
	}
}

func integrityInspectPrimary(db *gorm.DB, s *schema.Schema, columns map[string]integrityColumn, indexes map[string]migrationIndex, indexesKnown bool, emit func(DatabaseIntegrityCheck)) {
	var rows []struct {
		Name string
	}
	var err error
	switch db.Dialector.Name() {
	case "sqlite":
		err = db.Raw(`SELECT name FROM pragma_table_info(?) WHERE pk > 0 ORDER BY pk`, s.Table).Scan(&rows).Error
	case "mysql":
		err = db.Raw(`SELECT COLUMN_NAME AS name FROM information_schema.KEY_COLUMN_USAGE WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = ? AND CONSTRAINT_NAME = 'PRIMARY' ORDER BY ORDINAL_POSITION`, s.Table).Scan(&rows).Error
	case "postgres":
		err = db.Raw(`SELECT a.attname AS name FROM pg_catalog.pg_constraint c CROSS JOIN LATERAL unnest(c.conkey) WITH ORDINALITY AS k(attnum, position) JOIN pg_catalog.pg_attribute a ON a.attrelid = c.conrelid AND a.attnum = k.attnum WHERE c.conrelid = to_regclass(?) AND c.contype = 'p' ORDER BY k.position`, quoteIdentifierReadOnly("postgres", s.Table)).Scan(&rows).Error
	}
	check := DatabaseIntegrityCheck{Check: "primary_key", Table: s.Table, Object: "PRIMARY", Status: "passed"}
	if err != nil {
		check.Status, check.Message = "unsupported", "读取有序主键元数据失败"
		emit(check)
		return
	}
	var expected, actual []string
	for _, field := range s.PrimaryFields {
		if !field.IgnoreMigration {
			expected = append(expected, field.DBName)
		}
	}
	for _, row := range rows {
		actual = append(actual, row.Name)
	}
	check.Expected, check.Actual = strings.Join(expected, ","), strings.Join(actual, ",")
	if check.Expected != check.Actual {
		check.Status = "error"
		// Existing options tables intentionally use a single-column unique
		// index instead of a PK. Check the actual invariant, never create it.
		if s.Table == "options" && len(expected) == 1 && expected[0] == "key" && len(actual) == 0 {
			if _, exists := columns["key"]; exists {
				if !indexesKnown {
					check.Status = "unsupported"
				} else if integrityHasUnique(indexes, "key") {
					var nulls int64
					query := "SELECT COUNT(*) FROM " + quoteIdentifierReadOnly(db.Dialector.Name(), s.Table) + " WHERE " + quoteIdentifierReadOnly(db.Dialector.Name(), "key") + " IS NULL"
					if db.Raw(query).Scan(&nulls).Error != nil {
						check.Status = "unsupported"
					} else if nulls == 0 {
						check.Status, check.Actual = "warning", "historical unique(key), no NULL keys"
					} else {
						check.Count = nulls
					}
				}
			}
		}
	}
	check.Message = integrityComparisonMessage(check.Status, "主键定义与顺序")
	emit(check)
}

func integrityHasUnique(indexes map[string]migrationIndex, column string) bool {
	for _, index := range indexes {
		if index.Unique && migrationIndexMatches(index, migrationIndex{Unique: true, Columns: []string{column}}) {
			return true
		}
	}
	return false
}

func integrityIndexStatus(table string, actual, expected migrationIndex) string {
	if !actual.Valid {
		return "error"
	}
	if actual.Unsupported {
		return "unsupported"
	}
	// migrationIndexMatches intentionally permits a unique key to satisfy an
	// ordinary migration index. Auditing must catch the stricter write rule.
	if actual.Unique != expected.Unique {
		return "error"
	}
	wantPredicate, wantKnown := integrityExpressionKey(expected.Predicate)
	gotPredicate, gotKnown := integrityExpressionKey(actual.Predicate)
	if !wantKnown || !gotKnown {
		return "unsupported"
	}
	if wantPredicate != gotPredicate {
		if wantPredicate != "" && gotPredicate != "" {
			// Different SQL text can still describe the same set of rows.
			return "unsupported"
		}
		return "error"
	}
	// Predicate equivalence was checked without discarding quoted literals.
	// Avoid repeating it through the migration parser's looser tokenization.
	comparableActual, comparableExpected := actual, expected
	comparableActual.Predicate, comparableExpected.Predicate = "", ""
	if migrationIndexMatches(comparableActual, comparableExpected) {
		return "passed"
	}
	if migrationLegacyLogIndexMatches(table, actual, expected) {
		return "warning"
	}
	return "error"
}

func integrityIndexes(db *gorm.DB, table string) (map[string]migrationIndex, error) {
	indexes, err := migrationIndexes(db, table)
	if err != nil || db.Dialector.Name() != "sqlite" {
		return indexes, err
	}
	for name, index := range indexes {
		if index.Predicate == "" {
			continue
		}
		// The migration parser normalizes quoted identifiers. Keep the exact
		// predicate tokens here so double-quoted literals cannot compare equal.
		var ddl string
		if err := db.Raw(`SELECT sql FROM sqlite_master WHERE type = 'index' AND name = ? AND tbl_name = ?`, name, table).Scan(&ddl).Error; err != nil {
			return nil, err
		}
		tokens, known := integritySQLTokens(ddl)
		found := false
		if known {
			for i, token := range tokens {
				if token == "where" {
					predicate := tokens[i+1:]
					if len(predicate) > 0 && predicate[len(predicate)-1] == ";" {
						predicate = predicate[:len(predicate)-1]
					}
					index.Predicate = strings.Join(predicate, " ")
					found = len(predicate) > 0
					break
				}
			}
		}
		index.Unsupported = index.Unsupported || !known || !found
		indexes[name] = index
	}
	return indexes, nil
}

func integrityInspectIndexes(db *gorm.DB, s *schema.Schema, actual map[string]migrationIndex, emit func(DatabaseIntegrityCheck)) {
	expected := s.ParseIndexes()
	names := make([]string, 0, len(expected))
	for name := range expected {
		names = append(names, name)
	}
	sort.Strings(names)
	consumed := make(map[string]bool)
	for _, name := range names {
		definition := expected[name]
		// The additive migration rejects explicit sorting to avoid rebuilding;
		// read-only auditing can compare ordinary ASC/DESC without any DDL.
		comparable := definition
		comparable.Fields = append([]schema.IndexOption(nil), definition.Fields...)
		var directions []bool
		for i, field := range comparable.Fields {
			direction := strings.ToUpper(strings.TrimSpace(field.Sort))
			directions = append(directions, direction == "DESC")
			if direction == "ASC" || direction == "DESC" {
				comparable.Fields[i].Sort = ""
			}
		}
		want, err := expectedMigrationIndex(db, comparable)
		check := DatabaseIntegrityCheck{Check: "indexes", Table: s.Table, Object: name}
		check.Expected = fmt.Sprintf("unique=%t columns=%s partial=%t", want.Unique, strings.Join(want.Columns, ","), want.Predicate != "")
		got, exists := actual[name]
		consumed[name] = true
		switch {
		case err != nil || (definition.Class != "" && !strings.EqualFold(definition.Class, "UNIQUE")) || (definition.Type != "" && !strings.EqualFold(definition.Type, "btree")) || definition.Option != "":
			check.Status = "unsupported"
		case !exists:
			check.Status, check.Actual = "error", "missing"
		default:
			check.Status = integrityIndexStatus(s.Table, got, want)
			check.Actual = fmt.Sprintf("unique=%t columns=%s partial=%t valid=%t", got.Unique, strings.Join(got.Columns, ","), got.Predicate != "", got.Valid)
			if check.Status == "passed" || check.Status == "warning" {
				orderStatus := integrityIndexOrderStatus(db, s.Table, name, directions)
				if orderStatus != "passed" {
					check.Status = orderStatus
				}
			}
		}
		check.Message = integrityComparisonMessage(check.Status, "索引唯一性、列顺序、方向与条件")
		emit(check)
	}
	for _, field := range s.Fields {
		if field.DBName == "" || field.IgnoreMigration || field.PrimaryKey || field.TagSettings["UNIQUE"] == "" {
			continue
		}
		status := "error"
		for name, index := range actual {
			if index.Unique && migrationIndexMatches(index, migrationIndex{Unique: true, Columns: []string{field.DBName}}) {
				status = "passed"
				consumed[name] = true
				break
			}
			if index.Unique && index.Unsupported && len(index.Columns) == 1 && index.Columns[0] == field.DBName {
				status = "unsupported"
			}
		}
		emit(DatabaseIntegrityCheck{Check: "column_unique", Table: s.Table, Object: field.DBName, Status: status, Expected: "unconditional single-column unique key", Message: integrityComparisonMessage(status, "字段唯一约束")})
	}
	var extras []string
	for name := range actual {
		if !consumed[name] {
			extras = append(extras, name)
		}
	}
	sort.Strings(extras)
	for _, name := range extras {
		index := actual[name]
		status, message := "warning", "存在模型未声明的历史或扩展索引；不删除或修复"
		if !index.Valid {
			status, message = "error", "索引不可用或约束不能立即保证唯一性"
		} else if index.Unsupported {
			status, message = "unsupported", "扩展索引使用表达式、包含列或前缀，无法完整核验"
		} else {
			var primary []string
			for _, field := range s.PrimaryFields {
				primary = append(primary, field.DBName)
			}
			if len(primary) > 0 && index.Unique && migrationIndexMatches(index, migrationIndex{Unique: true, Columns: primary}) {
				status, message = "passed", "主键或等价唯一索引已登记"
			}
		}
		emit(DatabaseIntegrityCheck{Check: "index_inventory", Table: s.Table, Object: name, Status: status, Message: message})
	}
}

// migrationIndexes covers key column order but not ASC/DESC or operator classes.
// Read those separately; unsupported metadata never becomes an optimistic pass.
func integrityIndexOrderStatus(db *gorm.DB, table, name string, directions []bool) string {
	var rows []struct {
		Descending  bool
		NullsFirst  bool
		Unsupported bool
	}
	var err error
	switch db.Dialector.Name() {
	case "sqlite":
		err = db.Raw(`SELECT "desc" AS descending, COALESCE(coll, 'BINARY') <> 'BINARY' AS unsupported FROM pragma_index_xinfo(?) WHERE "key" = 1 ORDER BY seqno`, name).Scan(&rows).Error
	case "mysql":
		err = db.Raw(`SELECT COLLATION = 'D' AS descending, (COLLATION IS NULL OR INDEX_TYPE <> 'BTREE') AS unsupported FROM information_schema.STATISTICS WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = ? AND INDEX_NAME = ? ORDER BY SEQ_IN_INDEX`, table, name).Scan(&rows).Error
	case "postgres":
		err = db.Raw(`SELECT (i.indoption[n.position] & 1) <> 0 AS descending, (i.indoption[n.position] & 2) <> 0 AS nulls_first, (NOT opc.opcdefault OR am.amname <> 'btree' OR i.indcollation[n.position] <> COALESCE(a.attcollation, 0)) AS unsupported FROM pg_catalog.pg_index i JOIN pg_catalog.pg_class ic ON ic.oid = i.indexrelid JOIN pg_catalog.pg_am am ON am.oid = ic.relam CROSS JOIN LATERAL generate_series(0, i.indnkeyatts - 1) AS n(position) JOIN pg_catalog.pg_opclass opc ON opc.oid = i.indclass[n.position] LEFT JOIN pg_catalog.pg_attribute a ON a.attrelid = i.indrelid AND a.attnum = i.indkey[n.position] WHERE i.indrelid = to_regclass(?) AND ic.relname = ? ORDER BY n.position`, quoteIdentifierReadOnly("postgres", table), name).Scan(&rows).Error
	}
	if err != nil || len(rows) != len(directions) {
		return "unsupported"
	}
	for i, row := range rows {
		if row.Unsupported {
			return "unsupported"
		}
		if row.Descending != directions[i] {
			return "error"
		}
		if db.Dialector.Name() == "postgres" && row.NullsFirst != directions[i] {
			return "error"
		}
	}
	return "passed"
}

type integrityConstraint struct {
	Name        string
	Kind        string
	Expression  string
	Columns     []string `gorm:"-"`
	RefTable    string
	References  []string `gorm:"-"`
	OnDelete    string
	OnUpdate    string
	Invalid     bool
	Deferred    bool
	RefMismatch bool
	Unsupported bool
}

func integrityInspectConstraints(db *gorm.DB, s *schema.Schema, emit func(DatabaseIntegrityCheck)) {
	actual, checksKnown, err := integrityConstraints(db, s.Table)
	if err != nil {
		emit(DatabaseIntegrityCheck{Check: "constraints", Table: s.Table, Status: "unsupported", Message: "读取 CHECK 或外键元数据失败，无法核验定义"})
		return
	}
	used := make(map[string]bool)
	checks := s.ParseCheckConstraints()
	names := make([]string, 0, len(checks))
	for name, check := range checks {
		if check.Field == nil || !check.Field.IgnoreMigration {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	for _, name := range names {
		status := "error"
		if !checksKnown {
			status = "unsupported"
		}
		for _, got := range actual {
			nameMatches := got.Name == name || (db.Dialector.Name() == "sqlite" && strings.EqualFold(got.Name, name))
			if got.Kind != "check" || !nameMatches {
				continue
			}
			used[got.Kind+":"+got.Name] = true
			gotKey, gotKnown := integrityExpressionKey(got.Expression)
			wantKey, wantKnown := integrityExpressionKey(checks[name].Constraint)
			switch {
			case got.Invalid:
				status = "error"
			case got.Deferred || got.Unsupported || !checksKnown || !gotKnown || !wantKnown:
				status = "unsupported"
			case gotKey == wantKey:
				status = "passed"
			default:
				// General SQL equivalence is undecidable here. A differently
				// rendered expression is not proof of a broken constraint.
				status = "unsupported"
			}
		}
		emit(DatabaseIntegrityCheck{Check: "check_constraints", Table: s.Table, Object: name, Status: status, Expected: "model CHECK (expression redacted)", Message: integrityComparisonMessage(status, "CHECK 定义及启用状态")})
	}
	if len(names) == 0 {
		status, message := "passed", "模型未声明 CHECK 约束；额外约束单独列入清单"
		if !checksKnown {
			status, message = "unsupported", "当前数据库无法可靠枚举全部 CHECK 约束"
		}
		emit(DatabaseIntegrityCheck{Check: "check_constraints", Table: s.Table, Status: status, Message: message})
	}
	var expectedFK []integrityConstraint
	for _, relation := range s.Relationships.Relations {
		if relation == nil || relation.Field == nil || relation.Field.IgnoreMigration {
			continue
		}
		constraint := relation.ParseConstraint()
		if constraint == nil || constraint.Schema != s || constraint.ReferenceSchema == nil {
			continue
		}
		want := integrityConstraint{Name: constraint.Name, Kind: "foreign_key", RefTable: constraint.ReferenceSchema.Table, OnDelete: constraint.OnDelete, OnUpdate: constraint.OnUpdate}
		for _, field := range constraint.ForeignKeys {
			want.Columns = append(want.Columns, field.DBName)
		}
		for _, field := range constraint.References {
			want.References = append(want.References, field.DBName)
		}
		expectedFK = append(expectedFK, want)
	}
	sort.Slice(expectedFK, func(i, j int) bool { return expectedFK[i].Name < expectedFK[j].Name })
	for _, want := range expectedFK {
		status := "error"
		if db.Config.DisableForeignKeyConstraintWhenMigrating || db.Config.IgnoreRelationshipsWhenMigrating {
			status = "skipped"
		} else {
			for _, got := range actual {
				if got.Kind != "foreign_key" || (got.Name != want.Name && db.Dialector.Name() != "sqlite") {
					continue
				}
				if db.Dialector.Name() == "sqlite" && strings.Join(got.Columns, "\x00") != strings.Join(want.Columns, "\x00") {
					continue
				}
				used[got.Kind+":"+got.Name] = true
				status = integrityForeignKeyStatus(db.Dialector.Name(), got, want)
				if status == "passed" {
					break
				}
			}
		}
		emit(DatabaseIntegrityCheck{Check: "foreign_keys", Table: s.Table, Object: want.Name, Status: status, Expected: strings.Join(want.Columns, ",") + " -> " + want.RefTable + "(" + strings.Join(want.References, ",") + ")", Message: integrityComparisonMessage(status, "外键引用、列顺序与更新删除动作")})
	}
	if len(expectedFK) == 0 {
		emit(DatabaseIntegrityCheck{Check: "foreign_keys", Table: s.Table, Status: "passed", Message: "模型未声明外键，不根据字段名称额外要求外键"})
	}
	for _, got := range actual {
		if used[got.Kind+":"+got.Name] {
			continue
		}
		status := "warning"
		if got.Invalid {
			status = "error"
		} else if got.Deferred || got.Unsupported {
			status = "unsupported"
		}
		emit(DatabaseIntegrityCheck{Check: "constraint_inventory", Table: s.Table, Object: got.Name, Status: status, Actual: got.Kind, Message: "模型未声明的历史或扩展约束；无效约束单独标记，不执行修复"})
	}
}

func integrityForeignKeyStatus(dialect string, actual, expected integrityConstraint) string {
	if actual.Invalid || actual.RefMismatch {
		return "error"
	}
	if actual.Deferred || actual.Unsupported {
		return "unsupported"
	}
	if len(actual.References) == 0 || strings.Contains(strings.Join(actual.References, "\x00"), "\x00\x00") {
		return "unsupported"
	}
	for _, ref := range actual.References {
		if ref == "" {
			return "unsupported"
		}
	}
	if actual.RefTable != expected.RefTable || strings.Join(actual.Columns, "\x00") != strings.Join(expected.Columns, "\x00") || strings.Join(actual.References, "\x00") != strings.Join(expected.References, "\x00") {
		return "error"
	}
	for _, pair := range [][2]string{{actual.OnDelete, expected.OnDelete}, {actual.OnUpdate, expected.OnUpdate}} {
		normalize := func(action string) string {
			action = strings.ToUpper(strings.Join(strings.Fields(action), " "))
			if action == "" || (dialect == "mysql" && action == "RESTRICT") {
				return "NO ACTION"
			}
			return action
		}
		if normalize(pair[0]) != normalize(pair[1]) {
			return "error"
		}
	}
	return "passed"
}

func integrityConstraints(db *gorm.DB, table string) ([]integrityConstraint, bool, error) {
	type foreignRow struct {
		Name        string
		ColumnName  string
		RefTable    string
		RefColumn   string
		OnDelete    string
		OnUpdate    string
		Invalid     bool
		Deferred    bool
		RefMismatch bool
		Unsupported bool
	}
	var rows []foreignRow
	var result []integrityConstraint
	checksKnown := true
	var err error
	switch db.Dialector.Name() {
	case "sqlite":
		err = db.Raw(`SELECT 'sqlite_fk_' || id AS name, "from" AS column_name, "table" AS ref_table, "to" AS ref_column, on_delete, on_update FROM pragma_foreign_key_list(?) ORDER BY id, seq`, table).Scan(&rows).Error
		if err != nil {
			return nil, false, err
		}
		var ddl string
		if err = db.Raw(`SELECT sql FROM sqlite_master WHERE type = 'table' AND name = ?`, table).Scan(&ddl).Error; err != nil {
			return nil, false, err
		}
		result, checksKnown = integritySQLiteChecks(ddl)
		// SQLite can declare deferred FK constraints, but its FK pragma does
		// not expose deferrability. Avoid pretending that metadata is complete.
		tokens, known := integritySQLTokens(ddl)
		for i := range rows {
			rows[i].Unsupported = !known
		}
		for _, token := range tokens {
			if token == "deferrable" {
				for i := range rows {
					rows[i].Deferred = true
				}
			}
		}
	case "mysql":
		err = db.Raw(`SELECT k.CONSTRAINT_NAME AS name, k.COLUMN_NAME AS column_name, k.REFERENCED_TABLE_NAME AS ref_table, k.REFERENCED_COLUMN_NAME AS ref_column, r.DELETE_RULE AS on_delete, r.UPDATE_RULE AS on_update, k.REFERENCED_TABLE_SCHEMA <> DATABASE() AS ref_mismatch, r.MATCH_OPTION <> 'NONE' AS unsupported FROM information_schema.KEY_COLUMN_USAGE k JOIN information_schema.REFERENTIAL_CONSTRAINTS r ON r.CONSTRAINT_SCHEMA = k.CONSTRAINT_SCHEMA AND r.TABLE_NAME = k.TABLE_NAME AND r.CONSTRAINT_NAME = k.CONSTRAINT_NAME WHERE k.CONSTRAINT_SCHEMA = DATABASE() AND k.TABLE_NAME = ? AND k.REFERENCED_TABLE_NAME IS NOT NULL ORDER BY k.CONSTRAINT_NAME, k.ORDINAL_POSITION`, table).Scan(&rows).Error
		if err != nil {
			return nil, false, err
		}
		// Older MySQL/MariaDB releases do not expose CHECK enforcement. The
		// query deliberately fails closed to unsupported on those releases.
		checkErr := db.Raw(`SELECT c.CONSTRAINT_NAME AS name, 'check' AS kind, c.CHECK_CLAUSE AS expression, t.ENFORCED <> 'YES' AS invalid FROM information_schema.CHECK_CONSTRAINTS c JOIN information_schema.TABLE_CONSTRAINTS t ON t.CONSTRAINT_SCHEMA = c.CONSTRAINT_SCHEMA AND t.CONSTRAINT_NAME = c.CONSTRAINT_NAME WHERE t.CONSTRAINT_SCHEMA = DATABASE() AND t.TABLE_NAME = ? AND t.CONSTRAINT_TYPE = 'CHECK' ORDER BY c.CONSTRAINT_NAME`, table).Scan(&result).Error
		if checkErr != nil {
			checksKnown, result = false, nil
		}
	case "postgres":
		err = db.Raw(`SELECT c.conname AS name, a.attname AS column_name, rt.relname AS ref_table, ra.attname AS ref_column, CASE c.confdeltype WHEN 'a' THEN 'NO ACTION' WHEN 'r' THEN 'RESTRICT' WHEN 'c' THEN 'CASCADE' WHEN 'n' THEN 'SET NULL' WHEN 'd' THEN 'SET DEFAULT' END AS on_delete, CASE c.confupdtype WHEN 'a' THEN 'NO ACTION' WHEN 'r' THEN 'RESTRICT' WHEN 'c' THEN 'CASCADE' WHEN 'n' THEN 'SET NULL' WHEN 'd' THEN 'SET DEFAULT' END AS on_update, NOT c.convalidated OR EXISTS (SELECT 1 FROM pg_catalog.pg_trigger tr WHERE tr.tgconstraint = c.oid AND tr.tgenabled NOT IN ('O', 'A')) AS invalid, c.condeferrable AS deferred, COALESCE(c.confrelid <> to_regclass(quote_ident(rt.relname)), true) AS ref_mismatch, c.confmatchtype <> 's' AS unsupported FROM pg_catalog.pg_constraint c JOIN pg_catalog.pg_class rt ON rt.oid = c.confrelid CROSS JOIN LATERAL generate_subscripts(c.conkey, 1) AS n(position) JOIN pg_catalog.pg_attribute a ON a.attrelid = c.conrelid AND a.attnum = c.conkey[n.position] JOIN pg_catalog.pg_attribute ra ON ra.attrelid = c.confrelid AND ra.attnum = c.confkey[n.position] WHERE c.conrelid = to_regclass(?) AND c.contype = 'f' ORDER BY c.conname, n.position`, quoteIdentifierReadOnly("postgres", table)).Scan(&rows).Error
		if err != nil {
			return nil, false, err
		}
		err = db.Raw(`SELECT conname AS name, 'check' AS kind, pg_get_expr(conbin, conrelid) AS expression, NOT convalidated AS invalid, condeferrable AS deferred FROM pg_catalog.pg_constraint WHERE conrelid = to_regclass(?) AND contype = 'c' ORDER BY conname`, quoteIdentifierReadOnly("postgres", table)).Scan(&result).Error
		if err != nil {
			return nil, false, err
		}
	}
	for _, row := range rows {
		if len(result) == 0 || result[len(result)-1].Kind != "foreign_key" || result[len(result)-1].Name != row.Name {
			result = append(result, integrityConstraint{Name: row.Name, Kind: "foreign_key", RefTable: row.RefTable, OnDelete: row.OnDelete, OnUpdate: row.OnUpdate, Invalid: row.Invalid, Deferred: row.Deferred, RefMismatch: row.RefMismatch, Unsupported: row.Unsupported})
		}
		last := &result[len(result)-1]
		last.Columns = append(last.Columns, row.ColumnName)
		last.References = append(last.References, row.RefColumn)
	}
	return result, checksKnown, nil
}

// Preserve every quoted token. SQL comments, backslash escape modes and dollar
// quoting require dialect parsers; those expressions are explicitly unsupported.
func integritySQLTokens(text string) ([]string, bool) {
	var tokens []string
	for i := 0; i < len(text); {
		if unicode.IsSpace(rune(text[i])) {
			i++
			continue
		}
		if strings.HasPrefix(text[i:], "--") || strings.HasPrefix(text[i:], "/*") || text[i] == '#' || text[i] == '$' || text[i] == '\\' {
			return nil, false
		}
		start := i
		switch text[i] {
		case '\'', '"', '`', '[':
			end := text[i]
			if end == '[' {
				end = ']'
			}
			i++
			closed := false
			for i < len(text) {
				if text[i] == '\\' {
					return nil, false
				}
				if text[i] == end {
					i++
					if i < len(text) && text[i] == end {
						i++
						continue
					}
					closed = true
					break
				}
				i++
			}
			if !closed {
				return nil, false
			}
			tokens = append(tokens, text[start:i])
		case '(', ')', ',', ';', '=', '<', '>', '!', '+', '-', '*', '/', '%', '|', '&', '^', '~', ':':
			tokens = append(tokens, text[i:i+1])
			i++
		default:
			for i < len(text) && !strings.ContainsRune(" \t\r\n(),;=<>!+-*/%|&^~:'\"`[#$\\", rune(text[i])) {
				i++
			}
			tokens = append(tokens, strings.ToLower(text[start:i]))
		}
	}
	return tokens, true
}

func integrityExpressionKey(expression string) (string, bool) {
	tokens, known := integritySQLTokens(expression)
	if !known {
		return "", false
	}
	depth := 0
	for _, token := range tokens {
		if token == ";" {
			return "", false
		}
		if token == "(" {
			depth++
		} else if token == ")" {
			depth--
			if depth < 0 {
				return "", false
			}
		}
	}
	if depth != 0 {
		return "", false
	}
	for len(tokens) >= 2 && tokens[0] == "(" && tokens[len(tokens)-1] == ")" {
		depth, wraps := 0, true
		for i, token := range tokens {
			if token == "(" {
				depth++
			} else if token == ")" {
				depth--
			}
			if depth == 0 && i < len(tokens)-1 {
				wraps = false
				break
			}
		}
		if !wraps {
			break
		}
		tokens = tokens[1 : len(tokens)-1]
	}
	return strings.Join(tokens, "\x00"), true
}

func integritySQLiteChecks(ddl string) ([]integrityConstraint, bool) {
	tokens, known := integritySQLTokens(ddl)
	if !known || strings.TrimSpace(ddl) == "" {
		return nil, false
	}
	var checks []integrityConstraint
	for i, token := range tokens {
		if token != "check" {
			continue
		}
		if i+1 >= len(tokens) || tokens[i+1] != "(" {
			known = false
			continue
		}
		name := fmt.Sprintf("sqlite_check_%d", len(checks)+1)
		if i >= 2 && tokens[i-2] == "constraint" {
			name = tokens[i-1]
			if len(name) >= 2 && strings.ContainsRune("\"`[", rune(name[0])) {
				end := name[len(name)-1:]
				name = strings.ReplaceAll(name[1:len(name)-1], end+end, end)
			}
		}
		depth, end := 0, -1
		for j := i + 1; j < len(tokens); j++ {
			if tokens[j] == "(" {
				depth++
			} else if tokens[j] == ")" {
				depth--
				if depth == 0 {
					end = j
					break
				}
			}
		}
		if end < 0 {
			known = false
			continue
		}
		checks = append(checks, integrityConstraint{Name: name, Kind: "check", Expression: strings.Join(tokens[i+2:end], " ")})
	}
	return checks, known
}

// Objects are inventory only: extension objects are not corruption, and their
// bodies are never returned or executed. Expected includes registered archives.
func inspectIntegrityObjects(db *gorm.DB, expected map[string]struct{}, emit func(DatabaseIntegrityCheck)) {
	if emit == nil {
		return
	}
	if db == nil || db.Dialector == nil {
		emit(DatabaseIntegrityCheck{Check: "objects", Status: "unsupported", Message: "缺少数据库连接，无法枚举对象"})
		return
	}
	db = db.Session(&gorm.Session{Logger: logger.Default.LogMode(logger.Silent)})
	type object struct {
		Name  string
		Table string
		Kind  string
	}
	type inventory struct {
		Kind  string
		Query string
	}
	var inventories []inventory
	switch db.Dialector.Name() {
	case "sqlite":
		inventories = []inventory{{"relations", `SELECT name, tbl_name AS "table", type AS kind FROM sqlite_master WHERE type IN ('table', 'view', 'trigger') AND name NOT LIKE 'sqlite\_%' ESCAPE '\' ORDER BY type, name`}}
	case "mysql":
		inventories = []inventory{
			{"relations", `SELECT TABLE_NAME AS name, TABLE_NAME AS 'table', CASE TABLE_TYPE WHEN 'BASE TABLE' THEN 'table' ELSE 'view' END AS kind FROM information_schema.TABLES WHERE TABLE_SCHEMA = DATABASE() ORDER BY TABLE_NAME`},
			{"triggers", `SELECT TRIGGER_NAME AS name, EVENT_OBJECT_TABLE AS 'table', 'trigger' AS kind FROM information_schema.TRIGGERS WHERE TRIGGER_SCHEMA = DATABASE() ORDER BY TRIGGER_NAME`},
			{"routines", `SELECT ROUTINE_NAME AS name, '' AS 'table', LOWER(ROUTINE_TYPE) AS kind FROM information_schema.ROUTINES WHERE ROUTINE_SCHEMA = DATABASE() ORDER BY ROUTINE_NAME`},
			{"events", `SELECT EVENT_NAME AS name, '' AS 'table', 'event' AS kind FROM information_schema.EVENTS WHERE EVENT_SCHEMA = DATABASE() ORDER BY EVENT_NAME`},
		}
	case "postgres":
		inventories = []inventory{
			{"relations", `SELECT c.relname AS name, c.relname AS "table", CASE c.relkind WHEN 'r' THEN 'table' WHEN 'p' THEN 'table' WHEN 'v' THEN 'view' WHEN 'm' THEN 'materialized_view' WHEN 'S' THEN 'sequence' WHEN 'f' THEN 'foreign_table' END AS kind FROM pg_catalog.pg_class c JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace WHERE n.nspname = current_schema() AND c.relkind IN ('r', 'p', 'v', 'm', 'S', 'f') ORDER BY c.relkind, c.relname`},
			{"triggers", `SELECT t.tgname AS name, c.relname AS "table", 'trigger' AS kind FROM pg_catalog.pg_trigger t JOIN pg_catalog.pg_class c ON c.oid = t.tgrelid JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace WHERE n.nspname = current_schema() AND NOT t.tgisinternal ORDER BY c.relname, t.tgname`},
			{"routines", `SELECT p.proname AS name, '' AS "table", 'routine' AS kind FROM pg_catalog.pg_proc p JOIN pg_catalog.pg_namespace n ON n.oid = p.pronamespace WHERE n.nspname = current_schema() ORDER BY p.proname, p.oid`},
		}
	default:
		emit(DatabaseIntegrityCheck{Check: "objects", Status: "unsupported", Message: "当前方言未实现额外数据库对象清单"})
		return
	}
	if db.Dialector.Name() == "postgres" || db.Dialector.Name() == "mysql" {
		emit(DatabaseIntegrityCheck{Check: "objects_scope", Status: "unsupported", Message: "对象清单仅覆盖当前 schema/database 且当前账户可见的目录；其他 schema、数据库及不可见对象未核验"})
	}
	normalized := make(map[string]struct{}, len(expected))
	for table := range expected {
		normalized[strings.ToLower(table)] = struct{}{}
	}
	for _, inventory := range inventories {
		var objects []object
		if db.Raw(inventory.Query).Scan(&objects).Error != nil {
			emit(DatabaseIntegrityCheck{Check: "objects", Object: inventory.Kind, Status: "unsupported", Message: "对象目录不可读或当前版本不支持，无法确认清单完整性"})
			continue
		}
		var extras int64
		for _, object := range objects {
			_, registered := normalized[strings.ToLower(object.Name)]
			if object.Kind == "table" && registered {
				continue
			}
			extras++
			emit(DatabaseIntegrityCheck{Check: "object_inventory", Table: object.Table, Object: object.Name, Status: "warning", Actual: object.Kind, Message: "发现模型清单之外的数据库对象；可能属于历史版本或扩展，未执行或修改对象"})
		}
		emit(DatabaseIntegrityCheck{Check: "objects", Object: inventory.Kind, Status: "passed", Count: extras, RowsChecked: int64(len(objects)), Message: "已完成当前连接可见范围的对象枚举；不代表其他 schema 或权限范围全部可见"})
	}
}

func integrityCapacityStatus(expected, actual int64) string {
	if actual < expected {
		return "error"
	}
	if actual > expected {
		return "warning"
	}
	return "passed"
}

func integrityDecimalStatus(wp, ws, ap, as int64) string {
	if wp <= 0 || ap <= 0 || ws < 0 || as < 0 || ws > wp || as > ap {
		return "unsupported"
	}
	if as < ws || ap-as < wp-ws {
		return "error"
	}
	if wp != ap || ws != as {
		return "warning"
	}
	return "passed"
}

func integrityColumnDefaultStatus(dialect, table string, field *schema.Field, column integrityColumn) string {
	// SQLite deployments created before the price_amount default was added may
	// legitimately retain the old NOT NULL column definition. The application
	// supplies the full SubscriptionPlan on create, so preserve that schema and
	// report the narrow historical difference instead of claiming it is fatal.
	if dialect == "sqlite" && table == "subscription_plans" && field.DBName == "price_amount" && strings.TrimSpace(field.DefaultValue) == "0" && !column.Default.Valid {
		return "warning"
	}
	return integrityDefaultStatus(dialect, field, column.Default)
}

func integrityDefaultStatus(dialect string, field *schema.Field, actual sql.NullString) string {
	want := strings.TrimSpace(field.DefaultValue)
	kind := field.GORMDataType
	if kind == "" {
		kind = field.DataType
	}
	_, literalString := field.DefaultValueInterface.(string)
	if strings.EqualFold(want, "null") && !literalString {
		if !actual.Valid || strings.EqualFold(strings.TrimSpace(actual.String), "null") {
			return "passed"
		}
		return "warning"
	}
	if !actual.Valid {
		return "error"
	}
	got := strings.TrimSpace(actual.String)
	// Only remove a PG cast suffix when it is a built-in scalar type. Do not
	// strip arbitrary functions/operators or compare lowercased string data.
	if dialect == "postgres" {
		if pos := strings.LastIndex(got, "::"); pos >= 0 && integrityTypeLabel(got[pos+2:]) != "unrecognized" {
			got = strings.TrimSpace(got[:pos])
		}
	}
	for len(got) >= 2 && got[0] == '(' && got[len(got)-1] == ')' {
		inner := got[1 : len(got)-1]
		if strings.ContainsAny(inner, "()") {
			break
		}
		got = strings.TrimSpace(inner)
	}
	if kind == schema.String {
		if dialect == "mysql" {
			got = actual.String
		} else {
			tokens, known := integritySQLTokens(got)
			if !known || len(tokens) != 1 {
				return "unsupported"
			}
			got = tokens[0]
			if len(got) < 2 || (got[0] != '\'' && !(dialect == "sqlite" && got[0] == '"')) || got[len(got)-1] != got[0] {
				return "unsupported"
			}
			quote := got[:1]
			got = strings.ReplaceAll(got[1:len(got)-1], quote+quote, quote)
		}
		// MySQL returns literal string defaults without SQL quoting. Stripping
		// their quote characters would change the actual default value.
		if strings.Contains(got, "\\") {
			return "unsupported"
		}
		if value, ok := field.DefaultValueInterface.(string); ok {
			want = value
		}
		if want == got {
			return "passed"
		}
		return "error"
	}
	if len(got) >= 2 && got[0] == '\'' && got[len(got)-1] == '\'' {
		got = got[1 : len(got)-1]
	}
	if kind == schema.Bool {
		w, we := strconv.ParseBool(want)
		g, ge := strconv.ParseBool(got)
		if we == nil && ge == nil {
			if w == g {
				return "passed"
			}
			return "error"
		}
	}
	// Rat also accepts fractions and Go-style integer literals. SQL defaults
	// containing operators or non-decimal syntax require dialect evaluation.
	decimalLiteral := func(value string) bool {
		return value != "" && strings.IndexFunc(value, func(r rune) bool {
			return !(r >= '0' && r <= '9') && !strings.ContainsRune("+-.eE", r)
		}) < 0
	}
	if decimalLiteral(want) && decimalLiteral(got) {
		// A decimal point prevents Rat from interpreting leading-zero SQL
		// integer literals as octal.
		if !strings.ContainsAny(want, ".eE") {
			want += ".0"
		}
		if !strings.ContainsAny(got, ".eE") {
			got += ".0"
		}
		w, wok := new(big.Rat).SetString(want)
		g, gok := new(big.Rat).SetString(got)
		if wok && gok {
			if w.Cmp(g) == 0 {
				return "passed"
			}
			return "error"
		}
	}
	if strings.EqualFold(want, got) && (strings.EqualFold(want, "CURRENT_TIMESTAMP") || strings.EqualFold(want, "CURRENT_DATE")) {
		return "passed"
	}
	return "unsupported"
}
