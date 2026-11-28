package model

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func integrityDataTestDB(t *testing.T, models ...interface{}) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	require.NoError(t, err)
	pool, err := db.DB()
	require.NoError(t, err)
	pool.SetMaxOpenConns(1)
	t.Cleanup(func() { require.NoError(t, pool.Close()) })
	if len(models) != 0 {
		require.NoError(t, db.AutoMigrate(models...))
	}
	return db
}

func integrityDataTestChecks(t *testing.T, db *gorm.DB, model interface{}) []DatabaseIntegrityCheck {
	t.Helper()
	s, err := compatibilitySchema(db, model)
	require.NoError(t, err)
	var checks []DatabaseIntegrityCheck
	inspectIntegrityTableData(db, s, func(check DatabaseIntegrityCheck) { checks = append(checks, check) })
	return checks
}

func integrityDataTestCheck(t *testing.T, checks []DatabaseIntegrityCheck, name, object string) DatabaseIntegrityCheck {
	t.Helper()
	for _, check := range checks {
		if check.Check == name && check.Object == object {
			return check
		}
	}
	t.Fatalf("missing integrity check %s/%s", name, object)
	return DatabaseIntegrityCheck{}
}

func integrityDataTestDigest(source string) string {
	sum := sha256.Sum256([]byte(source))
	return hex.EncodeToString(sum[:])
}

func TestIntegrityDataStreamsPastDecodeFailureAndOldLimits(t *testing.T) {
	db := integrityDataTestDB(t, &Channel{})
	channels := make([]Channel, 300)
	for i := range channels {
		channels[i] = Channel{Id: i + 1, Key: "private-channel-key", Name: fmt.Sprintf("channel-%d", i)}
	}
	require.NoError(t, db.Session(&gorm.Session{SkipHooks: true}).CreateInBatches(channels, 100).Error)
	// SQLite stores this real value in an integer-affinity column. A native
	// integer Scan must reject it rather than silently truncating through Set.
	require.NoError(t, db.Exec("UPDATE channels SET response_time = ? WHERE id = ?", 1.5, 151).Error)
	require.NoError(t, db.Exec("UPDATE channels SET setting = ? WHERE id = ?", "{private-setting-secret", 300).Error)
	require.NoError(t, db.Exec("PRAGMA query_only = ON").Error)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tx := db.WithContext(ctx).Begin()
	require.NoError(t, tx.Error)
	defer tx.Rollback()
	checks := integrityDataTestChecks(t, tx, &Channel{})
	scan := integrityDataTestCheck(t, checks, "data.scan", "")
	require.Equal(t, "error", scan.Status)
	require.EqualValues(t, 300, scan.RowsChecked)
	require.EqualValues(t, 1, scan.Count)
	content := integrityDataTestCheck(t, checks, "data.content", "json.setting")
	require.Equal(t, "error", content.Status)
	require.EqualValues(t, 1, content.Count)
	encoded, err := json.Marshal(checks)
	require.NoError(t, err)
	require.NotContains(t, string(encoded), "private-channel-key")
	require.NotContains(t, string(encoded), "private-setting-secret")
	require.NoError(t, ctx.Err(), "streaming must not open a second connection or query inside the cursor")
}

func TestIntegrityDataValidatesRawJSONAcceptedByScanner(t *testing.T) {
	db := integrityDataTestDB(t, &PrefillGroup{})
	require.NoError(t, db.Create(&PrefillGroup{Name: "fixture", Type: "model", Items: JSONValue(`[]`)}).Error)
	require.NoError(t, db.Exec("UPDATE prefill_groups SET items = ?", "{private-json-secret").Error)
	checks := integrityDataTestChecks(t, db, &PrefillGroup{})
	require.Equal(t, "passed", integrityDataTestCheck(t, checks, "data.scan", "").Status)
	check := integrityDataTestCheck(t, checks, "data.content", "json.items")
	require.Equal(t, "error", check.Status)
	require.EqualValues(t, 1, check.Count)
}

func TestIntegrityDataCompilesWithoutRunningScripts(t *testing.T) {
	// Runtime initialization would throw; imports would need a linker/network.
	source := `import { remote } from "https://invalid.example/private-module"; throw new Error("must not run"); export const plugin = { remote };`
	counts := integrityDataCounts{}
	inspectIntegrityDecodedContent(context.Background(), &ScriptPlugin{Source: source, Digest: integrityDataTestDigest(source)}, counts)
	require.Empty(t, counts)
	broken := `export const privateSyntaxSecret = ;`
	inspectIntegrityDecodedContent(context.Background(), &ScriptPlugin{Source: broken, Digest: integrityDataTestDigest(broken)}, counts)
	require.EqualValues(t, 1, counts["script.syntax"])
	require.Zero(t, counts["script.source_digest"])
}

func TestIntegrityDataResourceLimitIsIncomplete(t *testing.T) {
	db := integrityDataTestDB(t, &ScriptPlugin{})
	source := strings.Repeat(" ", (1<<20)+1)
	require.NoError(t, db.Create(&ScriptPlugin{Key: "private-plugin-key", Version: "v1", Source: source, Digest: integrityDataTestDigest(source)}).Error)
	checks := integrityDataTestChecks(t, db, &ScriptPlugin{})
	require.Equal(t, "skipped", integrityDataTestCheck(t, checks, "data.content", "limit.script.syntax").Status)
	require.Equal(t, "skipped", integrityDataTestCheck(t, checks, "data.coverage", "").Status)
	for _, check := range checks {
		require.NotEqual(t, "error", check.Status)
	}
}

func TestIntegrityDataMissingColumnAndCancellationAreIncomplete(t *testing.T) {
	db := integrityDataTestDB(t)
	require.NoError(t, db.Exec("CREATE TABLE nexus_task_plugins (id INTEGER PRIMARY KEY)").Error)
	checks := integrityDataTestChecks(t, db, &TaskPlugin{})
	for _, check := range checks {
		require.Equal(t, "skipped", check.Status)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	checks = integrityDataTestChecks(t, db.WithContext(ctx), &TaskPlugin{})
	for _, check := range checks {
		require.Equal(t, "skipped", check.Status)
	}
}

func TestIntegrityTaskUsageMatchesProductionValidation(t *testing.T) {
	plugin := TaskPlugin{Name: "fixture", Version: "1", Schema: `{"n":{"path":"usage.n","max":10}}`, Expression: "n * 0.5"}
	require.True(t, integrityValidateTaskPluginContent(&plugin))
	plugin.Schema = `{"n":{"path":"usage.n","max":10,"unknown":true}}`
	require.False(t, integrityValidateTaskPluginContent(&plugin))
	plugin.Schema = `{"n":{"path":"usage.n","type":"enum","enum":["small","large"]}}`
	plugin.Expression = `n == "small" ? 1.0 : 2.0`
	require.False(t, integrityValidateTaskPluginContent(&plugin), "optional enum needs a valid default")
	plugin.Schema = `{"n":{"path":"usage.n","type":"enum","enum":["small","large"],"required":true}}`
	require.True(t, integrityValidateTaskPluginContent(&plugin))
	plugin.Expression = `len([1, 2])`
	require.False(t, integrityValidateTaskPluginContent(&plugin))
}

func TestIntegrityArchiveReadsAllRowsAndRedactsFindings(t *testing.T) {
	db := integrityDataTestDB(t)
	require.NoError(t, db.Exec("CREATE TABLE task_plugins (id INTEGER PRIMARY KEY, key TEXT, version TEXT, api_version INTEGER, source TEXT, source_hash TEXT, enabled BOOLEAN, active BOOLEAN, created_at INTEGER, extra TEXT)").Error)
	valid := `throw new Error("must not run"); export const plugin = {};`
	for i := 1; i <= 300; i++ {
		source, digest := valid, integrityDataTestDigest(valid)
		if i == 300 {
			source = `export const privateArchiveSecret = ;`
		}
		require.NoError(t, db.Exec("INSERT INTO task_plugins VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)", i, "private-archive-key", "1", 1, source, digest, true, true, 1, "extension").Error)
	}
	require.NoError(t, db.Exec("UPDATE task_plugins SET api_version = ? WHERE id = ?", "private-decode-secret", 150).Error)
	require.NoError(t, db.Exec("PRAGMA query_only = ON").Error)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var checks []DatabaseIntegrityCheck
	spec := compatibilitySpec{Source: "task_plugins", Model: &TaskPlugin{}}
	inspectIntegrityArchiveData(db.WithContext(ctx), spec, compatibilityUpstream, func(check DatabaseIntegrityCheck) { checks = append(checks, check) })
	scan := integrityDataTestCheck(t, checks, "archive.scan", "")
	require.Equal(t, "error", scan.Status)
	require.EqualValues(t, 300, scan.RowsChecked)
	require.EqualValues(t, 1, scan.Count)
	require.EqualValues(t, 1, integrityDataTestCheck(t, checks, "archive.content", "script.syntax").Count)
	require.EqualValues(t, 1, integrityDataTestCheck(t, checks, "archive.content", "script.source_digest").Count)
	encoded, err := json.Marshal(checks)
	require.NoError(t, err)
	for _, secret := range []string{"private-archive-key", "privateArchiveSecret", "private-decode-secret", integrityDataTestDigest(valid)} {
		require.NotContains(t, string(encoded), secret)
	}
	require.NoError(t, ctx.Err())
}

func TestIntegrityWalletNegativeBalanceRepaidDebtAndLaterBatch(t *testing.T) {
	db := integrityDataTestDB(t, &User{}, &RebateSystemState{}, &WalletCreditLot{}, &WalletLotHold{}, &WalletConsumptionSettlement{})
	users := make([]User, 300)
	for i := range users {
		users[i] = User{Id: i + 1, Username: fmt.Sprintf("integrity-user-%d", i), AffCode: fmt.Sprintf("integrity-aff-%d", i)}
	}
	users[0].Quota = -30
	users[299].Quota = 1
	require.NoError(t, db.Session(&gorm.Session{SkipHooks: true}).CreateInBatches(users, 100).Error)
	require.NoError(t, db.Create(&RebateSystemState{Key: walletCreditBaselineStateKey, Value: "initialized:test", UpdatedAt: time.Now()}).Error)
	settlements := []WalletConsumptionSettlement{
		{UserID: 1, FinalSettlementKey: strings.Repeat("a", 64), WalletQuota: 100, UnallocatedQuota: 100, DebtRepaidQuota: 70, FinalizedAt: time.Now()},
		{UserID: 2, FinalSettlementKey: strings.Repeat("b", 64), WalletQuota: 40, UnallocatedQuota: 40, DebtRepaidQuota: 40, FinalizedAt: time.Now()},
		// Refunded debt may have a smaller unallocated amount than historical
		// repayment. Only positive open debt participates in reconciliation.
		{UserID: 3, FinalSettlementKey: strings.Repeat("c", 64), WalletQuota: 100, UnallocatedQuota: 20, DebtRepaidQuota: 70, FinalizedAt: time.Now()},
	}
	require.NoError(t, db.Session(&gorm.Session{SkipHooks: true}).Create(&settlements).Error)
	require.NoError(t, db.Exec("PRAGMA query_only = ON").Error)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tx := db.WithContext(ctx).Begin()
	require.NoError(t, tx.Error)
	defer tx.Rollback()
	var checks []DatabaseIntegrityCheck
	inspectIntegrityWallet(tx, func(check DatabaseIntegrityCheck) { checks = append(checks, check) })
	check := integrityDataTestCheck(t, checks, "business.wallet_reconciliation", "")
	require.Equal(t, "error", check.Status)
	require.EqualValues(t, 300, check.RowsChecked)
	require.EqualValues(t, 1, check.Count)
	require.Contains(t, check.Message, "300")
	checks = nil
	inspectIntegrityBusinessRules(tx, func(check DatabaseIntegrityCheck) { checks = append(checks, check) })
	require.Equal(t, "passed", integrityDataTestCheck(t, checks, "business.rule", "settlement.amounts").Status)
	require.NoError(t, ctx.Err())
}

func TestIntegrityBusinessRetainsHistoryAfterEntityDeletion(t *testing.T) {
	db := integrityDataTestDB(t, &WalletReservation{}, &UserSubscription{}, &SubscriptionPlan{}, &ScriptPlugin{}, &ScriptPluginBinding{})
	require.NoError(t, db.Create(&WalletReservation{ReservationKey: strings.Repeat("d", 64), UserID: 999, TokenID: 999, SubscriptionID: 999, State: WalletReservationRefunded, ReservedQuota: 10, FinalQuota: 0, CreatedAt: time.Now(), UpdatedAt: time.Now()}).Error)
	require.NoError(t, db.Exec("INSERT INTO user_subscriptions (user_id, plan_id, amount_total, amount_used) VALUES (?, ?, ?, ?)", 999, 999, 0, 10).Error)
	plugin := ScriptPlugin{Key: "fixture", Version: "1"}
	require.NoError(t, db.Create(&plugin).Error)
	require.NoError(t, db.Create(&ScriptPluginBinding{ChannelID: 999, Model: "fixture", PluginID: plugin.ID}).Error)
	var checks []DatabaseIntegrityCheck
	inspectIntegrityBusinessRules(db, func(check DatabaseIntegrityCheck) { checks = append(checks, check) })
	for _, check := range checks {
		require.NotEqual(t, "error", check.Status, "%s", check.Object)
	}
	require.Equal(t, "passed", integrityDataTestCheck(t, checks, "business.rule", "script_binding.revision_reference").Status)
	require.NoError(t, db.Exec("UPDATE script_plugin_bindings SET plugin_id = ?", plugin.ID+100).Error)
	checks = nil
	inspectIntegrityBusinessRules(db, func(check DatabaseIntegrityCheck) { checks = append(checks, check) })
	require.Equal(t, "error", integrityDataTestCheck(t, checks, "business.rule", "script_binding.revision_reference").Status)
}
