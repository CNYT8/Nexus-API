package model

import (
	"database/sql"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

func integritySchemaTestChecks(t *testing.T, db *gorm.DB, value interface{}) []DatabaseIntegrityCheck {
	t.Helper()
	stmt := &gorm.Statement{DB: db}
	require.NoError(t, stmt.Parse(value))
	var checks []DatabaseIntegrityCheck
	inspectIntegritySchema(db, stmt.Schema, func(check DatabaseIntegrityCheck) { checks = append(checks, check) })
	return checks
}

func integritySchemaTestFind(t *testing.T, checks []DatabaseIntegrityCheck, kind, object string) DatabaseIntegrityCheck {
	t.Helper()
	for _, check := range checks {
		if check.Check == kind && check.Object == object {
			return check
		}
	}
	t.Fatalf("missing check %s/%s", kind, object)
	return DatabaseIntegrityCheck{}
}

func TestIntegritySchemaTypeCompatibility(t *testing.T) {
	for _, test := range []struct {
		name, dialect, want, got, status string
	}{
		{"PG integer alias", "postgres", "bigserial", "bigint", "passed"},
		{"PG bounded wider", "postgres", "smallint", "bigint", "warning"},
		{"PG truncating integer", "postgres", "bigint", "integer", "error"},
		{"PG varchar alias", "postgres", "varchar(64)", "character varying(64)", "passed"},
		{"PG longer text", "postgres", "varchar(64)", "text", "warning"},
		{"MySQL bool alias", "mysql", "boolean", "tinyint(1)", "passed"},
		{"MySQL unsigned mismatch", "mysql", "bigint unsigned", "bigint", "error"},
		{"MySQL wider text", "mysql", "text", "longtext", "warning"},
		{"MySQL shorter text", "mysql", "longtext", "text", "error"},
		{"MySQL nullable datetime rendering", "mysql", "datetime(3) NULL", "datetime(3)", "passed"},
		{"MySQL model list binary", "mysql", "text", "varbinary(1024)", "error"},
		{"SQLite integer affinity", "sqlite", "integer", "BIGINT", "passed"},
		{"SQLite text affinity", "sqlite", "text", "varchar(12)", "passed"},
		{"SQLite wrong affinity", "sqlite", "integer", "text", "error"},
		{"SQLite decimal not enforced", "sqlite", "decimal(10,2)", "numeric(10,2)", "unsupported"},
		{"SQLite legacy floating price", "sqlite", "decimal(10,6)", "float", "warning"},
		{"SQLite price text", "sqlite", "decimal(10,6)", "text", "error"},
		{"SQLite price binary", "sqlite", "decimal(10,6)", "blob", "error"},
		{"unknown domain", "postgres", "numeric(10,2)", "private_money", "unsupported"},
		{"time zone conversion", "postgres", "timestamptz", "timestamp", "unsupported"},
		{"fixed point cannot be float", "mysql", "decimal(10,2)", "double", "error"},
	} {
		t.Run(test.name, func(t *testing.T) {
			require.Equal(t, test.status, integrityTypeStatus(test.dialect, test.want, test.got))
		})
	}
}

func TestIntegritySchemaDecimalIntegerAndFractionCapacity(t *testing.T) {
	for _, test := range []struct {
		wp, ws, ap, as int64
		status         string
	}{
		{10, 2, 10, 2, "passed"},
		{10, 2, 12, 4, "warning"},
		{10, 2, 12, 2, "warning"},
		{10, 2, 10, 4, "error"},
		{10, 2, 12, 1, "error"},
		{10, 2, -1, -1, "unsupported"},
	} {
		require.Equal(t, test.status, integrityDecimalStatus(test.wp, test.ws, test.ap, test.as))
	}
}

func TestIntegritySchemaDefaultComparisonPreservesLiterals(t *testing.T) {
	for _, test := range []struct {
		name, dialect, want, got, status string
		dataType                         schema.DataType
		missing                          bool
	}{
		{"PG scalar cast", "postgres", "Active", "'Active'::character varying", "passed", schema.String, false},
		{"case sensitive string", "postgres", "Active", "'active'::text", "error", schema.String, false},
		{"empty string present", "sqlite", "", "''", "passed", schema.String, false},
		{"empty string missing", "sqlite", "", "", "error", schema.String, true},
		{"MySQL literal not quoted", "mysql", "Active", "Active", "passed", schema.String, false},
		{"MySQL quote is literal data", "mysql", "Active", "'Active'", "error", schema.String, false},
		{"MySQL surrounding spaces", "mysql", " Active ", " Active ", "passed", schema.String, false},
		{"SQLite GORM double quoted default", "sqlite", "Active", `"Active"`, "passed", schema.String, false},
		{"SQLite expression is not a literal", "sqlite", "a' || 'b", `'a' || 'b'`, "unsupported", schema.String, false},
		{"exact large integer", "postgres", "9223372036854775806", "9223372036854775807", "error", schema.Int, false},
		{"numeric scale rendering", "postgres", "0.00", "(0)::numeric", "passed", schema.Float, false},
		{"numeric exponent rendering", "postgres", "1e-3", "0.001", "passed", schema.Float, false},
		{"fraction is an expression", "postgres", "1.5", "(3/2)", "unsupported", schema.Float, false},
		{"boolean numeric rendering", "mysql", "true", "1", "passed", schema.Bool, false},
		{"unknown expression", "postgres", "now()", "clock_timestamp()", "unsupported", schema.Time, false},
		{"absent null default", "sqlite", "null", "", "passed", schema.String, true},
		{"escaped MySQL string", "mysql", `a\b`, `a\b`, "unsupported", schema.String, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			field := &schema.Field{DataType: test.dataType, DefaultValue: test.want}
			if test.dataType == schema.String && test.want != "null" {
				field.DefaultValueInterface = test.want
			}
			require.Equal(t, test.status, integrityDefaultStatus(test.dialect, field, sql.NullString{String: test.got, Valid: !test.missing}))
		})
	}
}

func TestIntegritySubscriptionPlanPriceDefaultCompatibility(t *testing.T) {
	stmt := &gorm.Statement{DB: compatibilityTestDB(t)}
	require.NoError(t, stmt.Parse(&SubscriptionPlan{}))
	price := stmt.Schema.FieldsByDBName["price_amount"]
	require.NotNil(t, price)
	for _, test := range []struct {
		name, dialect, table, column, want, actual, status string
		present                                            bool
	}{
		{"historical SQLite", "sqlite", "subscription_plans", "price_amount", "0", "", "warning", false},
		{"other table", "sqlite", "other_table", "price_amount", "0", "", "error", false},
		{"other column", "sqlite", "subscription_plans", "total_amount", "0", "", "error", false},
		{"PostgreSQL", "postgres", "subscription_plans", "price_amount", "0", "", "error", false},
		{"MySQL", "mysql", "subscription_plans", "price_amount", "0", "", "error", false},
		{"model changed", "sqlite", "subscription_plans", "price_amount", "1", "", "error", false},
		{"nonzero default", "sqlite", "subscription_plans", "price_amount", "0", "1", "error", true},
		{"explicit null", "sqlite", "subscription_plans", "price_amount", "0", "NULL", "unsupported", true},
		{"expression", "sqlite", "subscription_plans", "price_amount", "0", "(1-1)", "unsupported", true},
		{"matching zero", "sqlite", "subscription_plans", "price_amount", "0", "0", "passed", true},
	} {
		t.Run(test.name, func(t *testing.T) {
			field := *price
			field.DBName, field.DefaultValue = test.column, test.want
			column := integrityColumn{Type: "decimal(10,6)", Default: sql.NullString{String: test.actual, Valid: test.present}}
			var checks []DatabaseIntegrityCheck
			integrityInspectColumnAttributes(test.dialect, test.table, &field, column.Type, column, func(check DatabaseIntegrityCheck) {
				checks = append(checks, check)
			})
			require.Equal(t, test.status, integritySchemaTestFind(t, checks, "column_default", test.column).Status)
		})
	}
}

func TestIntegritySchemaIndexUniqueMustMatchExactly(t *testing.T) {
	want := migrationIndex{Name: "idx_plain", Columns: []string{"code"}}
	actual := migrationIndex{Name: want.Name, Columns: want.Columns, Unique: true, Valid: true}
	require.True(t, migrationIndexMatches(actual, want), "migration helper intentionally accepts a stricter unique key")
	require.Equal(t, "error", integrityIndexStatus("items", actual, want))
	actual.Unique = false
	require.Equal(t, "passed", integrityIndexStatus("items", actual, want))
	actual.Unsupported = true
	require.Equal(t, "unsupported", integrityIndexStatus("items", actual, want))
	actual.Valid = false
	require.Equal(t, "error", integrityIndexStatus("items", actual, want))
}

func TestIntegritySchemaLegacyLogIndexOnlyExactException(t *testing.T) {
	want := migrationIndex{Name: "idx_created_at_id", Columns: []string{"created_at", "id"}}
	actual := migrationIndex{Name: want.Name, Columns: []string{"id", "created_at"}, Valid: true}
	require.Equal(t, "warning", integrityIndexStatus("logs", actual, want))
	require.Equal(t, "error", integrityIndexStatus("other", actual, want))
	actual.Unique = true
	require.Equal(t, "error", integrityIndexStatus("logs", actual, want))
	actual.Unique, actual.Predicate = false, "id > 0"
	require.Equal(t, "error", integrityIndexStatus("logs", actual, want))
}

type integritySchemaFixture struct {
	ID       int64  `gorm:"primaryKey"`
	Code     string `gorm:"type:varchar(32);not null;default:ready;index:idx_integrity_fixture_code"`
	Optional int64
	Amount   int64 `gorm:"check:chk_integrity_amount,amount >= 0"`
}

func (integritySchemaFixture) TableName() string { return "integrity_schema_fixture" }

func TestIntegritySchemaSQLiteMigratedDefaultsAndTypes(t *testing.T) {
	db := compatibilityTestDB(t)
	require.NoError(t, db.AutoMigrate(&integritySchemaFixture{}))
	require.NoError(t, db.Exec(`PRAGMA query_only = ON`).Error)
	checks := integritySchemaTestChecks(t, db, &integritySchemaFixture{})
	for _, check := range checks {
		require.NotEqual(t, "error", check.Status, "%s/%s: %s", check.Check, check.Object, check.Message)
	}
	require.Equal(t, "passed", integritySchemaTestFind(t, checks, "column_default", "code").Status)
	require.Equal(t, "passed", integritySchemaTestFind(t, checks, "primary_key", "PRIMARY").Status)
}

type integritySortedIndexFixture struct {
	ID   int64  `gorm:"primaryKey"`
	Code string `gorm:"index:idx_integrity_sorted,sort:DESC,priority:1"`
	Rank int64  `gorm:"index:idx_integrity_sorted,sort:ASC,priority:2"`
}

func (integritySortedIndexFixture) TableName() string { return "integrity_sorted_fixture" }

func TestIntegritySchemaSQLiteExplicitIndexSort(t *testing.T) {
	db := compatibilityTestDB(t)
	require.NoError(t, db.AutoMigrate(&integritySortedIndexFixture{}))
	require.NoError(t, db.Exec(`PRAGMA query_only = ON`).Error)
	checks := integritySchemaTestChecks(t, db, &integritySortedIndexFixture{})
	require.Equal(t, "passed", integritySchemaTestFind(t, checks, "indexes", "idx_integrity_sorted").Status)
}

func TestIntegritySchemaSQLiteModelLimitsHistoricalStorage(t *testing.T) {
	for _, test := range []struct{ kind, status string }{
		{"TEXT", "passed"},
		{"CLOB", "passed"},
		{"VARCHAR(1024)", "warning"},
		{"BLOB", "error"},
		{"VARBINARY(1024)", "error"},
	} {
		t.Run(test.kind, func(t *testing.T) {
			db := compatibilityTestDB(t)
			require.NoError(t, db.Exec(`CREATE TABLE tokens (id INTEGER PRIMARY KEY, model_limits `+test.kind+`)`).Error)
			require.NoError(t, db.Exec(`PRAGMA query_only = ON`).Error)
			checks := integritySchemaTestChecks(t, db, &Token{})
			require.Equal(t, test.status, integritySchemaTestFind(t, checks, "model_limits_storage", "model_limits").Status)
		})
	}
}

func TestIntegritySchemaSQLiteReadOnlyAndRedacted(t *testing.T) {
	db := compatibilityTestDB(t)
	require.NoError(t, db.Exec(`CREATE TABLE integrity_schema_fixture (id INTEGER PRIMARY KEY, code VARCHAR(32) NOT NULL DEFAULT 'do-not-return-secret', optional INTEGER, amount INTEGER, extension TEXT, CONSTRAINT chk_integrity_amount CHECK (amount >= 0))`).Error)
	require.NoError(t, db.Exec(`CREATE INDEX idx_integrity_fixture_code ON integrity_schema_fixture(code)`).Error)
	require.NoError(t, db.Exec(`INSERT INTO integrity_schema_fixture (id, code, optional, amount, extension) VALUES (1, 'private-config', NULL, 2, 'keep')`).Error)
	var before []string
	require.NoError(t, db.Raw(`SELECT sql FROM sqlite_master WHERE tbl_name = 'integrity_schema_fixture' ORDER BY type, name`).Scan(&before).Error)
	// SQLite rejects accidental DDL/DML after fixture setup. This also guards
	// future calls to ensureMigration* from this inspection-only module.
	require.NoError(t, db.Exec(`PRAGMA query_only = ON`).Error)
	checks := integritySchemaTestChecks(t, db, &integritySchemaFixture{})
	require.Equal(t, "error", integritySchemaTestFind(t, checks, "column_default", "code").Status)
	require.Equal(t, "passed", integritySchemaTestFind(t, checks, "column_nullability", "optional").Status)
	require.Equal(t, "passed", integritySchemaTestFind(t, checks, "check_constraints", "chk_integrity_amount").Status)
	require.Equal(t, "passed", integritySchemaTestFind(t, checks, "primary_key", "PRIMARY").Status)
	require.Equal(t, "passed", integritySchemaTestFind(t, checks, "indexes", "idx_integrity_fixture_code").Status)
	require.Equal(t, "warning", integritySchemaTestFind(t, checks, "columns", "extension").Status)
	for _, check := range checks {
		text := fmt.Sprint(check)
		require.NotContains(t, text, "do-not-return-secret")
		require.NotContains(t, text, "private-config")
	}
	var after []string
	require.NoError(t, db.Raw(`SELECT sql FROM sqlite_master WHERE tbl_name = 'integrity_schema_fixture' ORDER BY type, name`).Scan(&after).Error)
	require.Equal(t, before, after)
	var value string
	require.NoError(t, db.Raw(`SELECT extension FROM integrity_schema_fixture WHERE id = 1`).Scan(&value).Error)
	require.Equal(t, "keep", value)
}

func TestIntegritySchemaSQLiteIndexDefinitionCounterexamples(t *testing.T) {
	for name, ddl := range map[string]string{
		"unexpected unique": `CREATE UNIQUE INDEX idx_integrity_fixture_code ON integrity_schema_fixture(code)`,
		"wrong column":      `CREATE INDEX idx_integrity_fixture_code ON integrity_schema_fixture(optional)`,
		"wrong direction":   `CREATE INDEX idx_integrity_fixture_code ON integrity_schema_fixture(code DESC)`,
		"wrong predicate":   `CREATE INDEX idx_integrity_fixture_code ON integrity_schema_fixture(code) WHERE amount > 0`,
		"expression":        `CREATE INDEX idx_integrity_fixture_code ON integrity_schema_fixture(lower(code))`,
		"collation":         `CREATE INDEX idx_integrity_fixture_code ON integrity_schema_fixture(code COLLATE NOCASE)`,
	} {
		t.Run(name, func(t *testing.T) {
			db := compatibilityTestDB(t)
			require.NoError(t, db.Exec(`CREATE TABLE integrity_schema_fixture (id INTEGER PRIMARY KEY, code TEXT, optional INTEGER, amount INTEGER)`).Error)
			require.NoError(t, db.Exec(ddl).Error)
			checks := integritySchemaTestChecks(t, db, &integritySchemaFixture{})
			status := "error"
			if name == "expression" || name == "collation" {
				status = "unsupported"
			}
			require.Equal(t, status, integritySchemaTestFind(t, checks, "indexes", "idx_integrity_fixture_code").Status)
		})
	}
}

func TestIntegritySchemaOptionsUniqueKeyCompatibility(t *testing.T) {
	for _, test := range []struct {
		name, index, values, status string
	}{
		{"historical unique", `CREATE UNIQUE INDEX legacy_options_key ON options(key)`, `('one', 'secret')`, "warning"},
		{"missing unique", `CREATE INDEX legacy_options_key ON options(key)`, `('one', 'secret')`, "error"},
		{"partial unique", `CREATE UNIQUE INDEX legacy_options_key ON options(key) WHERE key IS NOT NULL`, `('one', 'secret')`, "error"},
		{"NULL key", `CREATE UNIQUE INDEX legacy_options_key ON options(key)`, `(NULL, 'secret')`, "error"},
	} {
		t.Run(test.name, func(t *testing.T) {
			db := compatibilityTestDB(t)
			require.NoError(t, db.Exec(`CREATE TABLE options (key TEXT, value TEXT)`).Error)
			require.NoError(t, db.Exec(test.index).Error)
			require.NoError(t, db.Exec(`INSERT INTO options VALUES `+test.values).Error)
			require.NoError(t, db.Exec(`PRAGMA query_only = ON`).Error)
			checks := integritySchemaTestChecks(t, db, &Option{})
			require.Equal(t, test.status, integritySchemaTestFind(t, checks, "primary_key", "PRIMARY").Status)
		})
	}
}

func TestIntegritySchemaForeignKeyDefinitionCounterexamples(t *testing.T) {
	want := integrityConstraint{Columns: []string{"owner_id", "region"}, RefTable: "owners", References: []string{"id", "region"}, OnDelete: "CASCADE"}
	require.Equal(t, "passed", integrityForeignKeyStatus("postgres", want, want))
	for name, changed := range map[string]integrityConstraint{
		"wrong target": {Columns: want.Columns, RefTable: "other", References: want.References, OnDelete: want.OnDelete},
		"wrong order":  {Columns: []string{"region", "owner_id"}, RefTable: want.RefTable, References: want.References, OnDelete: want.OnDelete},
		"wrong action": {Columns: want.Columns, RefTable: want.RefTable, References: want.References, OnDelete: "RESTRICT"},
		"not valid":    {Invalid: true},
		"wrong schema": {Columns: want.Columns, RefTable: want.RefTable, References: want.References, OnDelete: want.OnDelete, RefMismatch: true},
	} {
		t.Run(name, func(t *testing.T) {
			require.Equal(t, "error", integrityForeignKeyStatus("postgres", changed, want))
		})
	}
	deferred := want
	deferred.Deferred = true
	require.Equal(t, "unsupported", integrityForeignKeyStatus("postgres", deferred, want))
	unverified := want
	unverified.Unsupported = true
	require.Equal(t, "unsupported", integrityForeignKeyStatus("postgres", unverified, want))
	implicit := want
	implicit.References = []string{"", ""}
	require.Equal(t, "unsupported", integrityForeignKeyStatus("sqlite", implicit, want))
}

func TestIntegritySchemaExpressionsKeepQuotedTokens(t *testing.T) {
	key := func(expression string) string {
		result, known := integrityExpressionKey(expression)
		require.True(t, known)
		return result
	}
	require.Equal(t, key(`((value >= 0))`), key(`value>=0`))
	require.Equal(t, key(`length(value) > 0`), key(`LENGTH ( value ) > 0`))
	require.NotEqual(t, key(`value = 'Active'`), key(`value = 'active'`))
	require.NotEqual(t, key(`value = "Active"`), key(`value = "active"`))
	require.NotEqual(t, key(`"Value" > 0`), key(`value > 0`))
	for _, expression := range []string{`value > 0 -- ignored`, `value > 0 /* ignored */`, `value = 'unterminated`, `value = $tag$secret$tag$`, `value > 0; SELECT 1`, `(value > 0`} {
		_, known := integrityExpressionKey(expression)
		require.False(t, known, expression)
	}
	want := migrationIndex{Name: "idx_partial", Columns: []string{"value"}, Predicate: `value = "Active"`}
	actual := migrationIndex{Name: want.Name, Columns: want.Columns, Valid: true, Predicate: `value = "active"`}
	require.Equal(t, "unsupported", integrityIndexStatus("items", actual, want))
	actual.Predicate = want.Predicate
	require.Equal(t, "passed", integrityIndexStatus("items", actual, want))
}

func TestIntegritySchemaSQLiteCheckParserPreservesLiteralCase(t *testing.T) {
	checks, known := integritySQLiteChecks(`CREATE TABLE sample (v TEXT, CONSTRAINT chk_v CHECK ((v <> 'Secret(X)')), CHECK (length(v) > 0))`)
	require.True(t, known)
	require.Len(t, checks, 2)
	require.Equal(t, "chk_v", checks[0].Name)
	require.Contains(t, checks[0].Expression, "'Secret(X)'")
	require.Equal(t, migrationPredicate("(v <> 'Secret(X)')"), migrationPredicate(checks[0].Expression))
	_, known = integritySQLiteChecks(`CREATE TABLE sample (v TEXT CHECK (length(v) > 0)`)
	// This parser does not certify a table's outer DDL; it only reads complete
	// CHECK groups. Physical syntax validity belongs to the engine check.
	require.True(t, known)
	_, known = integritySQLiteChecks(`CREATE TABLE sample (v TEXT CHECK (length(v) > 0`)
	require.False(t, known)
}

func TestIntegritySchemaObjectsInventoryDoesNotExecuteObjects(t *testing.T) {
	db := compatibilityTestDB(t)
	for _, ddl := range []string{
		`CREATE TABLE expected_table (id INTEGER PRIMARY KEY, value TEXT)`,
		`CREATE TABLE extension_table (id INTEGER PRIMARY KEY, value TEXT)`,
		`CREATE TABLE known_archive (id INTEGER PRIMARY KEY)`,
		`CREATE VIEW extension_view AS SELECT value FROM extension_table`,
		`CREATE TRIGGER extension_trigger AFTER INSERT ON expected_table BEGIN INSERT INTO extension_table VALUES (new.id, 'private-trigger-secret'); END`,
		`INSERT INTO expected_table VALUES (1, 'preserved')`,
		`PRAGMA query_only = ON`,
	} {
		require.NoError(t, db.Exec(ddl).Error)
	}
	var checks []DatabaseIntegrityCheck
	inspectIntegrityObjects(db, map[string]struct{}{"expected_table": {}, "known_archive": {}}, func(check DatabaseIntegrityCheck) { checks = append(checks, check) })
	for _, name := range []string{"extension_table", "extension_view", "extension_trigger"} {
		require.Equal(t, "warning", integritySchemaTestFind(t, checks, "object_inventory", name).Status)
	}
	for _, check := range checks {
		require.NotEqual(t, "known_archive", check.Object)
		require.NotContains(t, fmt.Sprint(check), "private-trigger-secret")
	}
	var count int64
	require.NoError(t, db.Table("extension_table").Count(&count).Error)
	require.EqualValues(t, 1, count)
}

func TestIntegritySchemaNilInputsAndMetadataFailure(t *testing.T) {
	var checks []DatabaseIntegrityCheck
	emit := func(check DatabaseIntegrityCheck) { checks = append(checks, check) }
	inspectIntegritySchema(nil, nil, emit)
	inspectIntegrityObjects(nil, nil, emit)
	require.Len(t, checks, 2)
	for _, check := range checks {
		require.Equal(t, "unsupported", check.Status)
	}
	db := compatibilityTestDB(t)
	pool, err := db.DB()
	require.NoError(t, err)
	require.NoError(t, pool.Close())
	checks = integritySchemaTestChecks(t, db, &integritySchemaFixture{})
	require.Equal(t, "unsupported", integritySchemaTestFind(t, checks, "columns", "").Status)
	for _, check := range checks {
		require.False(t, strings.Contains(check.Message, "sql: database is closed"))
	}
}
