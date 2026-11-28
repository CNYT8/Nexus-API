package model

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/Calcium-Ion/moejs"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	"github.com/expr-lang/expr"
	"github.com/expr-lang/expr/ast"
	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

// This is an allowlist, not a guess based on column names. Empty legacy optional
// JSON is supported; unknown text/configuration is not claimed to be validated.
// GORM JSON types are also checked. No database contents are included in reports.
var integrityJSONFields = map[string][]string{
	"Channel":             {"model_mapping", "status_code_mapping", "other_info", "setting", "param_override", "header_override", "settings", "channel_info"},
	"User":                {"setting"},
	"Log":                 {"other"},
	"Task":                {"properties", "private_data", "data"},
	"TaskPlugin":          {"schema"},
	"ScriptPlugin":        {"meta"},
	"PrefillGroup":        {"items"},
	"CustomOAuthProvider": {"access_policy"},
	"UserAccessToken":     {"scopes"},
}

// Options contain secrets/plain text as well as JSON. Only documented keys are
// parsed; neither arbitrary keys nor values from the database are emitted.
var integrityJSONOptions = map[string]bool{
	"ModelRatio": true, "ModelPrice": true, "CompletionRatio": true,
	"CacheRatio": true, "CreateCacheRatio": true, "ImageRatio": true,
	"AudioRatio": true, "AudioCompletionRatio": true, "GroupRatio": true,
	"GroupGroupRatio": true, "TopupGroupRatio": true, "UserUsableGroups": true,
	"ModelRequestRateLimitGroup": true, "billing_setting.billing_expr": true,
	"billing_setting.billing_mode": true, "task_setting.usage_plugins": true,
}

// Counts are keyed only by source-controlled rule/column identifiers.
type integrityDataCounts map[string]int64

func integrityDataContext(db *gorm.DB) context.Context {
	if db != nil && db.Statement != nil && db.Statement.Context != nil {
		return db.Statement.Context
	}
	return context.Background()
}

// Read the current row twice without advancing the cursor: first into raw
// values to validate JSON, then through GORM's native driver/model decoding.
// No sql.RawBytes destinations are used, so database/sql permits both Scans.
// Neither pass issues secondary SQL or runs AfterFind hooks.
func inspectIntegrityTableData(db *gorm.DB, s *schema.Schema, emit func(DatabaseIntegrityCheck)) {
	if emit == nil {
		return
	}
	if db == nil || s == nil {
		emit(DatabaseIntegrityCheck{Check: "data.scan", Status: "skipped", Message: "数据扫描缺少数据库或模型；未完成检查"})
		return
	}
	check := DatabaseIntegrityCheck{Check: "data.scan", Table: s.Table, Status: "passed", Expected: "所有模型列、所有行可解码"}
	ctx := integrityDataContext(db)
	available, metadataOK := integrityTableColumnSet(db, s.Table)
	if !metadataOK {
		check.Status, check.Message = "skipped", "无法读取数据扫描所需列元数据；结构检查另行报告"
		emit(check)
		return
	}
	var selected []string
	var fields []*schema.Field
	for _, name := range s.DBNames {
		field := s.FieldsByDBName[name]
		if field == nil {
			continue
		}
		if db.Dialector.Name() == "clickhouse" && s.Name == "Log" && field.Name == "ChannelName" {
			continue
		}
		if !available[strings.ToLower(name)] {
			check.Status, check.Object, check.Message = "skipped", name, "缺少模型列；避免查询中止一致性事务，结构检查另行报告"
			emit(check)
			return
		}
		selected = append(selected, quoteIdentifierReadOnly(db.Dialector.Name(), name))
		fields = append(fields, field)
	}
	if len(selected) == 0 {
		check.Status, check.Message = "unsupported", "模型没有可扫描的持久化列"
		emit(check)
		return
	}
	rows, err := db.Raw("SELECT " + strings.Join(selected, ", ") + " FROM " + quoteIdentifierReadOnly(db.Dialector.Name(), s.Table)).Rows()
	if err != nil {
		check.Status, check.Message = "skipped", "全表读取未能开始；详情已隐藏"
		emit(check)
		return
	}
	counts := integrityDataCounts{}
	jsonFields := make(map[string]bool)
	for _, name := range integrityJSONFields[s.Name] {
		jsonFields[name] = true
	}
	for _, field := range fields {
		if strings.Contains(strings.ToLower(string(field.DataType)), "json") || field.TagSettings["SERIALIZER"] == "json" {
			jsonFields[field.DBName] = true
		}
	}
	for rows.Next() {
		if ctx.Err() != nil {
			break
		}
		check.RowsChecked++
		raw := make([]interface{}, len(fields))
		destinations := make([]interface{}, len(fields))
		for i := range fields {
			destinations[i] = &raw[i]
		}
		if err := rows.Scan(destinations...); err != nil {
			if ctx.Err() != nil {
				break
			}
			check.Count++
			continue
		}
		for i, field := range fields {
			if jsonFields[field.DBName] {
				text, ok := integrityDataText(raw[i])
				if !ok && raw[i] != nil {
					counts["json."+field.DBName]++
				} else if ok && strings.TrimSpace(text) != "" && !json.Valid([]byte(text)) {
					counts["json."+field.DBName]++
				}
			}
		}
		modelValue := reflect.New(s.ModelType)
		// A fresh statement prevents one row's conversion error affecting later rows.
		if err := db.Session(&gorm.Session{NewDB: true}).ScanRows(rows, modelValue.Interface()); err != nil {
			if ctx.Err() != nil {
				break
			}
			check.Count++
			continue
		}
		for _, field := range fields {
			fieldValue, _ := field.ValueOf(ctx, modelValue)
			if integrityNonfinite(fieldValue) {
				counts["finite."+field.DBName]++
			}
		}
		inspectIntegrityDecodedContent(ctx, modelValue.Interface(), counts)
	}
	iterationErr := rows.Err()
	closeErr := rows.Close()
	if check.Count != 0 {
		check.Status, check.Message = "error", "存在无法按模型解码的数据行；字段内容和驱动错误已隐藏"
	}
	if iterationErr != nil || closeErr != nil {
		check.Status, check.Message = "skipped", "读取或关闭数据游标未完成；详情已隐藏"
	}
	if ctx.Err() != nil {
		check.Status, check.Message = "skipped", "数据扫描被取消或达到时限；未完成全表检查"
	}
	check.Actual = strconv.FormatInt(check.RowsChecked, 10) + " 行已读取"
	emit(check)
	if check.Status == "skipped" && check.Count > 0 {
		emit(DatabaseIntegrityCheck{Check: "data.decode", Table: s.Table, Status: "error", Count: check.Count, RowsChecked: check.RowsChecked, Message: "中断前已发现无法解码的记录；字段内容和驱动错误已隐藏"})
	}
	objects := make([]string, 0, len(counts))
	for object := range counts {
		objects = append(objects, object)
	}
	sort.Strings(objects)
	contentSkipped := false
	for _, object := range objects {
		content := DatabaseIntegrityCheck{Check: "data.content", Table: s.Table, Object: object, Status: "error", Count: counts[object], RowsChecked: check.RowsChecked, Expected: "已登记内容格式、语法及摘要匹配", Actual: strconv.FormatInt(counts[object], 10), Message: "已登记内容规则失败；不输出字段值、源码、凭据或解析器错误"}
		if strings.HasPrefix(object, "limit.") {
			content.Status, content.Message = "skipped", "内容超出内存语法检查资源限制；未确认其语法有效性"
			contentSkipped = true
		}
		emit(content)
	}
	if len(counts) == 0 && check.Status == "passed" {
		emit(DatabaseIntegrityCheck{Check: "data.content", Table: s.Table, Status: "passed", RowsChecked: check.RowsChecked, Message: "已登记的 JSON、有限数值及表达式/源码规则检查完成；未执行内容"})
	}
	if check.Status == "skipped" || contentSkipped {
		emit(DatabaseIntegrityCheck{Check: "data.coverage", Table: s.Table, Status: "skipped", RowsChecked: check.RowsChecked, Message: "数据扫描或内容检查未完成，覆盖范围无法完整确认"})
	} else {
		emit(DatabaseIntegrityCheck{Check: "data.coverage", Table: s.Table, Status: "unsupported", Message: "仅覆盖显式登记的内容规则；未知配置、自定义字段及脚本运行语义未校验，不执行脚本或联网"})
	}
}

func integrityTableColumnSet(db *gorm.DB, table string) (map[string]bool, bool) {
	if db == nil || strings.TrimSpace(table) == "" {
		return nil, false
	}
	available := make(map[string]bool)
	var columns []struct{ Name string }
	var query string
	switch db.Dialector.Name() {
	case "clickhouse":
		query = "SELECT name FROM system.columns WHERE database = currentDatabase() AND table = ?"
	case "postgres":
		query = "SELECT column_name AS name FROM information_schema.columns WHERE table_schema = current_schema() AND table_name = ?"
	case "mysql":
		query = "SELECT COLUMN_NAME AS name FROM information_schema.COLUMNS WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = ?"
	case "sqlite":
		query = "SELECT name FROM pragma_table_info(?)"
	default:
		return nil, false
	}
	if err := db.Raw(query, table).Scan(&columns).Error; err != nil {
		return nil, false
	}
	for _, column := range columns {
		available[strings.ToLower(column.Name)] = true
	}
	return available, len(available) != 0
}

func integrityDataText(value interface{}) (string, bool) {
	if value == nil {
		return "", true
	}
	v := reflect.ValueOf(value)
	for v.Kind() == reflect.Ptr {
		if v.IsNil() {
			return "", true
		}
		v = v.Elem()
	}
	if v.Kind() == reflect.String {
		return v.String(), true
	}
	if v.Kind() == reflect.Slice && v.Type().Elem().Kind() == reflect.Uint8 {
		return string(v.Bytes()), true
	}
	// Struct-backed JSON was decoded by its model Scanner.
	return "", false
}

func integrityNonfinite(value interface{}) bool {
	if value == nil {
		return false
	}
	v := reflect.ValueOf(value)
	for v.Kind() == reflect.Ptr {
		if v.IsNil() {
			return false
		}
		v = v.Elem()
	}
	return (v.Kind() == reflect.Float32 || v.Kind() == reflect.Float64) && (math.IsNaN(v.Float()) || math.IsInf(v.Float(), 0))
}

func integritySourceHashMatches(source, digest string) bool {
	sum := sha256.Sum256([]byte(source))
	return len(digest) == sha256.Size*2 && strings.EqualFold(digest, hex.EncodeToString(sum[:]))
}

func integrityCompileScript(source string) bool {
	if len(source) == 0 || len(source) > 1<<20 {
		return false
	}
	// pkg/jsplugin.Compile calls newRuntime and executes module initialization.
	// Reuse only its underlying parser/compiler, never a runtime or linker.
	_, err := moejs.Compile("integrity-review.js", source)
	return err == nil
}

var integrityTaskUsageName = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]{0,63}$`)
var integrityTaskUsagePath = regexp.MustCompile(`^[a-zA-Z0-9_-]+(\.[a-zA-Z0-9_-]+){0,7}$`)

type integrityTaskUsageGuard struct{ err error }

func (g *integrityTaskUsageGuard) Visit(node *ast.Node) {
	switch n := (*node).(type) {
	case *ast.IdentifierNode, *ast.IntegerNode, *ast.FloatNode, *ast.BoolNode, *ast.StringNode, *ast.ConditionalNode:
	case *ast.UnaryNode:
		if n.Operator != "+" && n.Operator != "-" && n.Operator != "!" && n.Operator != "not" {
			g.err = errors.New("unsupported task usage operator")
		}
	case *ast.BinaryNode:
		switch n.Operator {
		case "+", "-", "*", "/", "%", "<", "<=", ">", ">=", "==", "!=", "&&", "||", "and", "or":
		default:
			g.err = errors.New("unsupported task usage operator")
		}
	default:
		g.err = errors.New("task usage expression accepts scalar arithmetic and conditions only")
	}
}

func integrityFiniteNonnegative(value float64) bool {
	return value >= 0 && !math.IsNaN(value) && !math.IsInf(value, 0)
}

func integrityCompileUsage(snapshot *TaskUsageSnapshot) bool {
	if snapshot == nil || len(snapshot.Schema) == 0 || len(snapshot.Schema) > 32 || len(snapshot.Expression) == 0 || len(snapshot.Expression) > 4096 {
		return false
	}
	env := make(map[string]interface{}, len(snapshot.Schema))
	for name, field := range snapshot.Schema {
		if !integrityTaskUsageName.MatchString(name) || len(field.Path) > 256 || !integrityTaskUsagePath.MatchString(field.Path) {
			return false
		}
		if len(field.Enum) > 0 {
			if field.Type != "" && field.Type != "enum" || len(field.Enum) > 64 {
				return false
			}
			seen := make(map[string]bool, len(field.Enum))
			for _, option := range field.Enum {
				if option == "" || len(option) > 128 || strings.ContainsAny(option, "\r\n\x00") || seen[option] {
					return false
				}
				seen[option] = true
			}
			value := field.DefaultString
			if value == "" && field.Required {
				value = field.Enum[0]
			}
			if !seen[value] {
				return false
			}
			env[name] = value
			continue
		}
		if field.Type == "boolean" {
			env[name] = false
			continue
		}
		if field.Type != "" && field.Type != "number" || !integrityFiniteNonnegative(field.Max) || field.Max <= 0 || field.Max > 1e12 || !integrityFiniteNonnegative(field.Default) || field.Default > field.Max {
			return false
		}
		env[name] = float64(0)
	}
	guard := &integrityTaskUsageGuard{}
	program, err := expr.Compile(snapshot.Expression, expr.Env(env), expr.AsFloat64(), expr.DisableAllBuiltins(), expr.MaxNodes(256), expr.Optimize(false), expr.Patch(guard))
	return err == nil && program != nil && guard.err == nil
}

func integrityValidateTaskPluginContent(row *TaskPlugin) bool {
	if len(row.Name) == 0 || len(row.Name) > 96 || strings.TrimSpace(row.Name) != row.Name || len(row.Version) == 0 || len(row.Version) > 64 || strings.TrimSpace(row.Version) != row.Version || len(row.Schema) > 16384 || !json.Valid([]byte(row.Schema)) {
		return false
	}
	var fields map[string]TaskUsageField
	decoder := json.NewDecoder(strings.NewReader(row.Schema))
	decoder.DisallowUnknownFields()
	return decoder.Decode(&fields) == nil && integrityCompileUsage(&TaskUsageSnapshot{Schema: fields, Expression: row.Expression})
}

func inspectIntegrityDecodedContent(ctx context.Context, value interface{}, counts integrityDataCounts) {
	if ctx.Err() != nil {
		return
	}
	switch row := value.(type) {
	case *ScriptPlugin:
		if !integritySourceHashMatches(row.Source, row.Digest) {
			counts["script.source_digest"]++
		}
		if len(row.Source) > 1<<20 {
			counts["limit.script.syntax"]++
		} else if ctx.Err() == nil && !integrityCompileScript(row.Source) {
			counts["script.syntax"]++
		}
	case *TaskPlugin:
		if !integrityValidateTaskPluginContent(row) {
			counts["expression.task_usage"]++
		}
	case *Task:
		if billing := row.PrivateData.BillingContext; billing != nil && billing.UsageSnapshot != nil && !integrityCompileUsage(billing.UsageSnapshot) {
			counts["expression.task_snapshot"]++
		}
		for _, text := range []string{row.PrivateData.ScriptPluginState, row.PrivateData.ScriptPluginUsage} {
			if strings.TrimSpace(text) != "" && !json.Valid([]byte(text)) {
				counts["json.script_snapshot"]++
			}
		}
	case *Option:
		if !integrityJSONOptions[row.Key] {
			return
		}
		if !json.Valid([]byte(row.Value)) {
			counts["json.registered_option"]++
			return
		}
		if row.Key == "billing_setting.billing_expr" {
			var expressions map[string]string
			if json.Unmarshal([]byte(row.Value), &expressions) != nil {
				counts["expression.billing_option"]++
				return
			}
			for _, source := range expressions {
				if ctx.Err() != nil {
					return
				}
				if len(source) > 1<<20 {
					counts["limit.expression.billing_option"]++
					continue
				}
				if err := billingexpr.ValidateSyntax(source); err != nil {
					counts["expression.billing_option"]++
				}
			}
		}
	}
}

// Called only once for the main snapshot, after all streaming cursors close.
// Helpers never open global DB, take a write lock, initialize or repair data.
func inspectIntegrityBusiness(db *gorm.DB, emit func(DatabaseIntegrityCheck)) {
	if db == nil || emit == nil {
		return
	}
	if !integritySnapshotStep(db, func() { inspectIntegrityWallet(db, emit) }, emit) {
		return
	}
	inspectIntegrityBusinessRules(db, emit)
}

func inspectIntegrityWallet(db *gorm.DB, emit func(DatabaseIntegrityCheck)) {
	check := DatabaseIntegrityCheck{Check: "business.wallet_reconciliation", Table: "users", Status: "passed", Expected: "quota = lot remaining - active holds - open debt"}
	for _, prerequisite := range []struct {
		model   interface{}
		columns []string
	}{
		{&RebateSystemState{}, []string{"key", "value", "updated_at"}},
		{&User{}, []string{"id", "quota", "deleted_at"}},
		{&WalletCreditLot{}, []string{"user_id", "quota_remaining"}},
		{&WalletLotHold{}, []string{"user_id", "quota_held"}},
		{&WalletConsumptionSettlement{}, []string{"user_id", "unallocated_quota", "debt_repaid_quota"}},
	} {
		if _, ready := integrityBusinessTable(db, prerequisite.model, prerequisite.columns); !ready {
			check.Status, check.Message = "skipped", "钱包核对所需表或列不可用；结构检查另行报告"
			emit(check)
			return
		}
	}
	active, err := walletCreditBaselineState(db)
	if err != nil {
		check.Status, check.Message = "skipped", "钱包账本初始化状态无法确认；未完成核对（详情已隐藏）"
		emit(check)
		return
	}
	if !active {
		check.Object = "baseline_not_initialized"
		check.Status, check.Message = "skipped", "钱包来源账本尚未初始化；不以账本恒等式判断历史余额"
		emit(check)
		return
	}
	var examples []string
	for after := 0; ; {
		if integrityDataContext(db).Err() != nil {
			check.Status, check.Message = "skipped", "钱包核对被取消或达到时限；未完成全部用户"
			break
		}
		mismatches, next, done, err := ReconcileWalletCreditBatch(db, after, 256)
		if err != nil {
			check.Status, check.Message = "skipped", "钱包来源账本核对未完成（详情已隐藏）"
			break
		}
		check.Count += int64(len(mismatches))
		for _, mismatch := range mismatches {
			if len(examples) < 5 {
				examples = append(examples, strconv.Itoa(mismatch.UserID))
			}
		}
		var batchRows int64
		if next > after && db.Model(&User{}).Where("id > ? AND id <= ?", after, next).Count(&batchRows).Error != nil {
			check.Status, check.Message = "skipped", "无法读取已核对用户数量；核对未完成（详情已隐藏）"
			break
		}
		check.RowsChecked += batchRows
		if done {
			break
		}
		if next <= after {
			check.Status, check.Message = "skipped", "钱包核对分页未前进；扫描已停止且未完成"
			break
		}
		after = next
	}
	if integrityDataContext(db).Err() != nil {
		check.Status, check.Message = "skipped", "钱包核对被取消或达到时限；未完成全部用户"
	}
	if check.Count > 0 {
		if check.Status == "skipped" {
			emit(DatabaseIntegrityCheck{Check: "business.wallet_mismatches", Table: "users", Status: "error", Count: check.Count, RowsChecked: check.RowsChecked, Message: "中断前已发现钱包恒等式不匹配；仅列出最多 5 个用户 ID: " + strings.Join(examples, ", ")})
		} else {
			check.Status = "error"
			check.Message = "钱包恒等式不匹配；仅列出最多 5 个用户 ID: " + strings.Join(examples, ", ")
		}
	}
	check.Actual = strconv.FormatInt(check.Count, 10) + " 个不匹配用户"
	emit(check)
}

// Predicates are entirely source-controlled and portable across the supported
// relational dialects. No user-provided SQL or identifiers are interpolated.
type integrityBusinessRule struct {
	name          string
	model         interface{}
	columns       []string
	predicate     string
	parent        interface{}
	parentColumns []string
	join          string
}

func inspectIntegrityBusinessRules(db *gorm.DB, emit func(DatabaseIntegrityCheck)) {
	// Deleted users/tokens/channels/plans do not invalidate retained history.
	// Only durable ledger/revision references are treated as required.
	rules := []integrityBusinessRule{
		{name: "lot.amounts", model: &WalletCreditLot{}, columns: []string{"quota_total", "quota_remaining", "eligible_money_micros", "eligible_money_remaining", "quota_per_unit_micros"}, predicate: "c.quota_total <= 0 OR c.quota_remaining < 0 OR c.quota_remaining > c.quota_total OR c.eligible_money_micros < 0 OR c.eligible_money_remaining < 0 OR c.eligible_money_remaining > c.eligible_money_micros OR c.quota_per_unit_micros < 0"},
		{name: "settlement.amounts", model: &WalletConsumptionSettlement{}, columns: []string{"pre_consumed_quota", "wallet_quota", "eligible_quota_consumed", "eligible_money_consumed_micros", "unallocated_quota", "debt_repaid_quota"}, predicate: "c.pre_consumed_quota < 0 OR c.wallet_quota < 0 OR c.eligible_quota_consumed < 0 OR c.eligible_money_consumed_micros < 0 OR c.unallocated_quota < 0 OR c.debt_repaid_quota < 0"},
		{name: "allocation.amounts", model: &WalletConsumptionAllocation{}, columns: []string{"quota_consumed", "eligible_quota_consumed", "eligible_money_consumed_micros"}, predicate: "c.quota_consumed <= 0 OR c.eligible_quota_consumed < 0 OR c.eligible_quota_consumed > c.quota_consumed OR c.eligible_money_consumed_micros < 0"},
		{name: "hold.amounts", model: &WalletLotHold{}, columns: []string{"quota_held"}, predicate: "c.quota_held < 0"},
		{name: "reservation.amounts", model: &WalletReservation{}, columns: []string{"reserved_quota", "final_quota"}, predicate: "c.reserved_quota < 0 OR c.final_quota < 0"},
		{name: "repayment.amounts", model: &WalletDebtRepayment{}, columns: []string{"quota_repaid", "money_retired_micros"}, predicate: "c.quota_repaid < 0 OR c.money_retired_micros < 0"},
		{name: "rebate.amounts", model: &RebateRecord{}, columns: []string{"eligible_quota", "eligible_money_micros", "rate_basis_points", "reward_money_micros", "reward_quota", "discarded_reward_money_micros"}, predicate: "c.eligible_quota < 0 OR c.eligible_money_micros < 0 OR c.rate_basis_points < 0 OR c.rate_basis_points > 10000 OR c.reward_money_micros < 0 OR c.reward_quota < 0 OR c.discarded_reward_money_micros < 0"},
		{name: "subscription.amounts", model: &UserSubscription{}, columns: []string{"amount_total", "amount_used"}, predicate: "c.amount_total < 0 OR c.amount_used < 0"},
		{name: "plan.amounts", model: &SubscriptionPlan{}, columns: []string{"price_amount", "total_amount", "max_purchase_per_user"}, predicate: "c.price_amount < 0 OR c.total_amount < 0 OR c.max_purchase_per_user < 0"},
		{name: "allocation.lot_reference", model: &WalletConsumptionAllocation{}, columns: []string{"lot_id", "user_id"}, parent: &WalletCreditLot{}, parentColumns: []string{"id", "user_id"}, join: "c.lot_id = p.id", predicate: "p.id IS NULL OR c.user_id <> p.user_id"},
		{name: "allocation.settlement_reference", model: &WalletConsumptionAllocation{}, columns: []string{"final_settlement_key", "user_id"}, parent: &WalletConsumptionSettlement{}, parentColumns: []string{"id", "final_settlement_key", "user_id"}, join: "c.final_settlement_key = p.final_settlement_key", predicate: "p.id IS NULL OR c.user_id <> p.user_id"},
		{name: "hold.lot_reference", model: &WalletLotHold{}, columns: []string{"lot_id", "user_id"}, parent: &WalletCreditLot{}, parentColumns: []string{"id", "user_id"}, join: "c.lot_id = p.id", predicate: "p.id IS NULL OR c.user_id <> p.user_id"},
		{name: "hold.reservation_reference", model: &WalletLotHold{}, columns: []string{"reservation_key", "user_id"}, parent: &WalletReservation{}, parentColumns: []string{"id", "reservation_key", "user_id"}, join: "c.reservation_key = p.reservation_key", predicate: "p.id IS NULL OR c.user_id <> p.user_id"},
		{name: "repayment.lot_reference", model: &WalletDebtRepayment{}, columns: []string{"lot_id", "user_id"}, parent: &WalletCreditLot{}, parentColumns: []string{"id", "user_id"}, join: "c.lot_id = p.id", predicate: "p.id IS NULL OR c.user_id <> p.user_id"},
		{name: "repayment.settlement_reference", model: &WalletDebtRepayment{}, columns: []string{"final_settlement_key", "user_id"}, parent: &WalletConsumptionSettlement{}, parentColumns: []string{"id", "final_settlement_key", "user_id"}, join: "c.final_settlement_key = p.final_settlement_key", predicate: "p.id IS NULL OR c.user_id <> p.user_id"},
		{name: "script_binding.revision_reference", model: &ScriptPluginBinding{}, columns: []string{"plugin_id"}, parent: &ScriptPlugin{}, parentColumns: []string{"id"}, join: "c.plugin_id = p.id", predicate: "p.id IS NULL"},
	}
	for _, rule := range rules {
		if integrityDataContext(db).Err() != nil {
			emit(DatabaseIntegrityCheck{Check: "business.rules", Status: "skipped", Message: "业务规则检查被取消或达到时限；剩余规则未检查"})
			return
		}
		if !integritySnapshotStep(db, func() { inspectIntegrityBusinessRule(db, rule, emit) }, emit) {
			return
		}
	}
	if integrityDataContext(db).Err() != nil {
		emit(DatabaseIntegrityCheck{Check: "business.rules", Status: "skipped", Message: "业务规则检查被取消或达到时限；覆盖范围无法完整确认"})
		return
	}
	emit(DatabaseIntegrityCheck{Check: "business.coverage", Status: "unsupported", Message: "未将可删除用户/令牌/渠道/套餐与历史记录的关联视为强外键；负钱包余额合法，已还款退款不按创建时额度上界误报；未登记业务关系不作完整性保证"})
}

func inspectIntegrityBusinessRule(db *gorm.DB, rule integrityBusinessRule, emit func(DatabaseIntegrityCheck)) {
	child, ready := integrityBusinessTable(db, rule.model, rule.columns)
	check := DatabaseIntegrityCheck{Check: "business.rule", Table: child, Object: rule.name, Status: "passed", Expected: "0"}
	from := quoteIdentifierReadOnly(db.Dialector.Name(), child) + " c"
	if ready && rule.parent != nil {
		parent, parentReady := integrityBusinessTable(db, rule.parent, rule.parentColumns)
		ready = parentReady
		from += " LEFT JOIN " + quoteIdentifierReadOnly(db.Dialector.Name(), parent) + " p ON " + rule.join
	}
	if !ready {
		check.Status, check.Message = "skipped", "规则所需表或列不可用；结构检查另行报告"
		emit(check)
		return
	}
	query := "SELECT COUNT(*), COALESCE(SUM(CASE WHEN " + rule.predicate + " THEN 1 ELSE 0 END), 0) FROM " + from
	if err := db.Raw(query).Row().Scan(&check.RowsChecked, &check.Count); err != nil {
		check.Status, check.Message = "skipped", "业务一致性查询未完成；详情已隐藏"
	} else if check.Count != 0 {
		check.Status, check.Message = "error", "存在违反已登记数值或耐久引用规则的记录；不输出业务内容"
	}
	if integrityDataContext(db).Err() != nil && check.Status != "error" {
		check.Status, check.Message = "skipped", "业务规则检查被取消或达到时限；未完成检查"
	}
	check.Actual = strconv.FormatInt(check.Count, 10)
	emit(check)
}

func integrityBusinessTable(db *gorm.DB, model interface{}, names []string) (string, bool) {
	if db == nil {
		return "", false
	}
	stmt := &gorm.Statement{DB: db}
	if stmt.Parse(model) != nil {
		return "", false
	}
	table := stmt.Schema.Table
	available, ok := integrityTableColumnSet(db, table)
	if !ok {
		return table, false
	}
	for _, name := range names {
		if !available[strings.ToLower(name)] {
			return table, false
		}
	}
	return table, true
}
