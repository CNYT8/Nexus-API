package model

import (
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestSubscriptionSQLiteMigrationPreservesLegacyOverflow(t *testing.T) {
	for _, legacy := range []bool{false, true} {
		name := "new_database"
		if legacy {
			name = "existing_database"
		}
		t.Run(name, func(t *testing.T) {
			db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
			require.NoError(t, err)
			pool, err := db.DB()
			require.NoError(t, err)
			pool.SetMaxOpenConns(1)
			previousDB, previousSQLite := DB, common.UsingSQLite
			DB, common.UsingSQLite = db, true
			t.Cleanup(func() {
				DB, common.UsingSQLite = previousDB, previousSQLite
				_ = pool.Close()
			})

			if legacy {
				require.NoError(t, db.Exec("CREATE TABLE subscription_plans (id integer PRIMARY KEY, title varchar(128) NOT NULL, price_amount decimal(10,6) NOT NULL)").Error)
				require.NoError(t, db.Exec("INSERT INTO subscription_plans (id, title, price_amount) VALUES (1, 'legacy', 9.99)").Error)
			}
			require.NoError(t, ensureSubscriptionPlanTableSQLite())
			require.NoError(t, ensureSubscriptionPlanTableSQLite())
			require.True(t, db.Migrator().HasColumn(&SubscriptionPlan{}, "allow_wallet_overflow"))
			require.True(t, db.Migrator().HasColumn(&SubscriptionPlan{}, "downgrade_group"))
			columns, err := integrityColumns(db, "subscription_plans")
			require.NoError(t, err)
			price := columns["price_amount"]
			require.False(t, price.Nullable)
			if legacy {
				require.False(t, price.Default.Valid, "migration must preserve the historical price definition")
			} else {
				require.True(t, price.Default.Valid)
				require.Equal(t, "0", price.Default.String)
			}
			var before string
			require.NoError(t, db.Raw("SELECT sql FROM sqlite_master WHERE type = 'table' AND name = 'subscription_plans'").Scan(&before).Error)
			require.NoError(t, db.Exec("PRAGMA query_only = ON").Error)
			checks := integritySchemaTestChecks(t, db, &SubscriptionPlan{})
			wantDefaultStatus := "passed"
			if legacy {
				wantDefaultStatus = "warning"
			}
			require.Equal(t, wantDefaultStatus, integritySchemaTestFind(t, checks, "column_default", "price_amount").Status)
			var after string
			require.NoError(t, db.Raw("SELECT sql FROM sqlite_master WHERE type = 'table' AND name = 'subscription_plans'").Scan(&after).Error)
			require.Equal(t, before, after, "integrity inspection must not change the table")
			require.NoError(t, db.Exec("PRAGMA query_only = OFF").Error)
			if legacy {
				var row struct {
					Title               string
					PriceAmount         float64
					AllowWalletOverflow *bool
					DowngradeGroup      string
				}
				require.NoError(t, db.Table("subscription_plans").Where("id = ?", 1).Take(&row).Error)
				require.Equal(t, "legacy", row.Title)
				require.Equal(t, 9.99, row.PriceAmount)
				require.Nil(t, row.AllowWalletOverflow)
				require.Empty(t, row.DowngradeGroup)
			}

			allowOverflow := false
			plan := SubscriptionPlan{Title: "explicit-policy", PriceAmount: 2, AllowWalletOverflow: &allowOverflow, DowngradeGroup: "default"}
			require.NoError(t, db.Create(&plan).Error)
			var saved SubscriptionPlan
			require.NoError(t, db.First(&saved, plan.Id).Error)
			require.NotNil(t, saved.AllowWalletOverflow)
			require.False(t, *saved.AllowWalletOverflow)
			require.Equal(t, "default", saved.DowngradeGroup)
			require.NoError(t, db.Model(&saved).Updates(map[string]interface{}{"allow_wallet_overflow": true, "downgrade_group": "vip"}).Error)
			require.NoError(t, db.First(&saved, plan.Id).Error)
			require.True(t, *saved.AllowWalletOverflow)
			require.Equal(t, "vip", saved.DowngradeGroup)
			zeroPrice := SubscriptionPlan{Title: "zero-price"}
			require.NoError(t, db.Create(&zeroPrice).Error)
			var savedZeroPrice SubscriptionPlan
			require.NoError(t, db.First(&savedZeroPrice, zeroPrice.Id).Error)
			require.Zero(t, savedZeroPrice.PriceAmount, "GORM supplies the zero price even for the historical column")
		})
	}
}

func TestSubscriptionSQLiteMissingPriceRequiresEmptyTable(t *testing.T) {
	for _, populated := range []bool{false, true} {
		name := "empty"
		if populated {
			name = "existing_plans"
		}
		t.Run(name, func(t *testing.T) {
			db := compatibilityTestDB(t)
			previousDB, previousSQLite := DB, common.UsingSQLite
			DB, common.UsingSQLite = db, true
			t.Cleanup(func() { DB, common.UsingSQLite = previousDB, previousSQLite })
			require.NoError(t, db.Exec("CREATE TABLE subscription_plans (id integer PRIMARY KEY, title varchar(128) NOT NULL)").Error)
			if populated {
				require.NoError(t, db.Exec("INSERT INTO subscription_plans (id, title) VALUES (1, 'unknown-price')").Error)
			}
			var before string
			require.NoError(t, db.Raw("SELECT sql FROM sqlite_master WHERE type = 'table' AND name = 'subscription_plans'").Scan(&before).Error)
			for attempt := 0; attempt < 2; attempt++ {
				err := ensureSubscriptionPlanTableSQLite()
				if populated {
					require.ErrorContains(t, err, "requires an explicit price backfill")
					var after string
					require.NoError(t, db.Raw("SELECT sql FROM sqlite_master WHERE type = 'table' AND name = 'subscription_plans'").Scan(&after).Error)
					require.Equal(t, before, after, "reject before adding any columns")
					var title string
					require.NoError(t, db.Raw("SELECT title FROM subscription_plans WHERE id = 1").Scan(&title).Error)
					require.Equal(t, "unknown-price", title)
					continue
				}
				require.NoError(t, err)
				columns, err := integrityColumns(db, "subscription_plans")
				require.NoError(t, err)
				price := columns["price_amount"]
				require.False(t, price.Nullable)
				require.False(t, price.Default.Valid, "ADD must not permit a zero-price backfill after a concurrent insert")
			}
		})
	}
}

func TestSubscriptionSQLiteMissingPriceRejectsInsertAfterPreflight(t *testing.T) {
	db := compatibilityTestDB(t)
	previousDB, previousSQLite := DB, common.UsingSQLite
	DB, common.UsingSQLite = db, true
	t.Cleanup(func() { DB, common.UsingSQLite = previousDB, previousSQLite })
	require.NoError(t, db.Exec("CREATE TABLE subscription_plans (id integer PRIMARY KEY, title varchar(128) NOT NULL)").Error)

	// Reproduce the ordering of another writer inserting after the empty-table
	// check and before ADD. No timing or parallel goroutine is needed.
	injected := false
	var insertErr error
	const callback = "test:insert_plan_before_price_add"
	require.NoError(t, db.Callback().Raw().Before("gorm:raw").Register(callback, func(tx *gorm.DB) {
		if injected || !strings.HasPrefix(tx.Statement.SQL.String(), "ALTER TABLE `subscription_plans` ADD COLUMN `price_amount` ") {
			return
		}
		injected = true
		insertErr = db.Exec("INSERT INTO subscription_plans (id, title) VALUES (1, 'concurrent-unknown-price')").Error
		if insertErr != nil {
			tx.AddError(insertErr)
		}
	}))
	t.Cleanup(func() { _ = db.Callback().Raw().Remove(callback) })

	err := ensureSubscriptionPlanTableSQLite()
	require.True(t, injected)
	require.NoError(t, insertErr)
	require.Error(t, err, "SQLite must reject ADD instead of setting the concurrent plan price to zero")
	require.False(t, db.Migrator().HasColumn(&SubscriptionPlan{}, "price_amount"))
	var title string
	require.NoError(t, db.Raw("SELECT title FROM subscription_plans WHERE id = 1").Scan(&title).Error)
	require.Equal(t, "concurrent-unknown-price", title)
}
