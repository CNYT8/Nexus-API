package model

import (
	"context"
	"fmt"
	"math"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupUserAffiliateTest(t *testing.T) {
	t.Helper()
	setupUserUpdateIntegrityTest(t)
	clearCreditSourceBaseline(t)
	oldNewUser, oldInvitee, oldInviter := common.QuotaForNewUser, common.QuotaForInvitee, common.QuotaForInviter
	payment := operation_setting.GetPaymentSetting()
	oldConfirmed, oldVersion := payment.ComplianceConfirmed, payment.ComplianceTermsVersion
	t.Cleanup(func() {
		common.QuotaForNewUser, common.QuotaForInvitee, common.QuotaForInviter = oldNewUser, oldInvitee, oldInviter
		payment.ComplianceConfirmed, payment.ComplianceTermsVersion = oldConfirmed, oldVersion
	})
	common.QuotaForNewUser, common.QuotaForInvitee, common.QuotaForInviter = 0, 0, 0
	payment.ComplianceConfirmed = false
	payment.ComplianceTermsVersion = operation_setting.CurrentComplianceTermsVersion
}

func TestRegistrationCountsInvitationsIndependentlyOfRewards(t *testing.T) {
	for _, useTx := range []bool{false, true} {
		for _, testCase := range []struct {
			name          string
			confirmed     bool
			staleTerms    bool
			inviterReward int
			wantReward    int
			wantQuota     int
		}{
			{name: "zero reward", confirmed: true, wantQuota: 130},
			{name: "negative reward disabled", confirmed: true, inviterReward: -20, wantQuota: 130},
			{name: "unconfirmed", inviterReward: 20, wantQuota: 100},
			{name: "stale terms", confirmed: true, staleTerms: true, inviterReward: 20, wantQuota: 100},
			{name: "reward enabled", confirmed: true, inviterReward: 20, wantReward: 20, wantQuota: 130},
		} {
			t.Run(fmt.Sprintf("tx=%t/%s", useTx, testCase.name), func(t *testing.T) {
				setupUserAffiliateTest(t)
				enableCreditSourceBaseline(t)
				common.QuotaForNewUser, common.QuotaForInvitee, common.QuotaForInviter = 100, 30, testCase.inviterReward
				payment := operation_setting.GetPaymentSetting()
				payment.ComplianceConfirmed = testCase.confirmed
				if testCase.staleTerms {
					payment.ComplianceTermsVersion = "obsolete"
				}
				inviter := creditSourceTestUser(t, "affiliate-inviter", 500)
				require.NoError(t, DB.Model(&inviter).Updates(map[string]interface{}{
					"aff_count": 4, "aff_quota": 50, "aff_history": 80,
				}).Error)

				for index := 1; index <= 2; index++ {
					// The insertion argument is authoritative even if a caller
					// forgot to populate (or populated a stale) InviterId.
					invitee := User{Username: fmt.Sprintf("affiliate-child-%d", index), InviterId: inviter.Id + 1000}
					if useTx {
						require.NoError(t, DB.Transaction(func(tx *gorm.DB) error {
							return invitee.InsertWithTx(tx, inviter.Id)
						}))
					} else {
						require.NoError(t, invitee.Insert(inviter.Id))
					}
					assert.Equal(t, inviter.Id, invitee.InviterId)
					assert.Equal(t, testCase.wantQuota, invitee.Quota)
					var saved User
					require.NoError(t, DB.First(&saved, invitee.Id).Error)
					assert.Equal(t, inviter.Id, saved.InviterId)
					assert.Equal(t, testCase.wantQuota, saved.Quota)
					var inviterRow User
					require.NoError(t, DB.First(&inviterRow, inviter.Id).Error)
					assert.Equal(t, 4+index, inviterRow.AffCount)
					assert.Equal(t, 50+index*testCase.wantReward, inviterRow.AffQuota)
					assert.Equal(t, 80+index*testCase.wantReward, inviterRow.AffHistoryQuota)
					assert.Equal(t, 500, inviterRow.Quota)
				}
			})
		}
	}
}

func TestRegistrationWithoutInviterClearsStaleRelationship(t *testing.T) {
	setupUserAffiliateTest(t)
	inviter := creditSourceTestUser(t, "unused-inviter", 0)
	for index, useTx := range []bool{false, true} {
		user := User{Username: fmt.Sprintf("no-inviter-%d", index), InviterId: inviter.Id}
		if useTx {
			require.NoError(t, DB.Transaction(func(tx *gorm.DB) error { return user.InsertWithTx(tx, 0) }))
		} else {
			require.NoError(t, user.Insert(0))
		}
		var saved User
		require.NoError(t, DB.First(&saved, user.Id).Error)
		assert.Zero(t, saved.InviterId)
	}
	var saved User
	require.NoError(t, DB.First(&saved, inviter.Id).Error)
	assert.Zero(t, saved.AffCount)
}

func TestOAuthBindingFailureRollsBackInvitationAndRewards(t *testing.T) {
	setupUserAffiliateTest(t)
	enableCreditSourceBaseline(t)
	common.QuotaForNewUser, common.QuotaForInvitee, common.QuotaForInviter = 100, 30, 20
	operation_setting.GetPaymentSetting().ComplianceConfirmed = true
	inviter := creditSourceTestUser(t, "rollback-inviter", 0)
	require.NoError(t, DB.Create(&UserOAuthBinding{UserId: inviter.Id, ProviderId: 1, ProviderUserId: "taken"}).Error)
	invitee := User{Username: "rollback-invitee"}
	err := DB.Transaction(func(tx *gorm.DB) error {
		if err := invitee.InsertWithTx(tx, inviter.Id); err != nil {
			return err
		}
		return CreateUserOAuthBindingWithTx(tx, &UserOAuthBinding{UserId: invitee.Id, ProviderId: 1, ProviderUserId: "taken"})
	})
	require.ErrorContains(t, err, "already bound")
	var saved User
	require.NoError(t, DB.First(&saved, inviter.Id).Error)
	assert.Zero(t, saved.AffCount)
	assert.Zero(t, saved.AffQuota)
	assert.Zero(t, saved.AffHistoryQuota)
	var count int64
	require.NoError(t, DB.Unscoped().Model(&User{}).Where("id = ?", invitee.Id).Count(&count).Error)
	assert.Zero(t, count)
	require.NoError(t, DB.Model(&WalletCreditLot{}).Where("user_id = ?", invitee.Id).Count(&count).Error)
	assert.Zero(t, count)
}

func TestRegistrationRejectsInvalidInviterWithoutSavingUser(t *testing.T) {
	for _, kind := range []string{"missing", "deleted", "self", "negative", "overflow"} {
		t.Run(kind, func(t *testing.T) {
			setupUserAffiliateTest(t)
			inviter := creditSourceTestUser(t, "invalid-inviter", 0)
			inviterID := inviter.Id
			invitee := User{Username: "invalid-invitee"}
			switch kind {
			case "missing":
				inviterID += 1000
			case "deleted":
				require.NoError(t, DB.Delete(&inviter).Error)
			case "self":
				invitee.Id = inviter.Id + 1000
				inviterID = invitee.Id
			case "negative":
				inviterID = -1
			case "overflow":
				require.NoError(t, DB.Model(&inviter).Update("aff_count", math.MaxInt32).Error)
			}
			require.Error(t, invitee.Insert(inviterID))
			var count int64
			require.NoError(t, DB.Unscoped().Model(&User{}).Where("username = ?", invitee.Username).Count(&count).Error)
			assert.Zero(t, count)
			var saved User
			require.NoError(t, DB.Unscoped().First(&saved, inviter.Id).Error)
			if kind == "overflow" {
				assert.Equal(t, math.MaxInt32, saved.AffCount)
			} else {
				assert.Zero(t, saved.AffCount)
			}
			assert.Zero(t, saved.AffQuota)
			assert.Zero(t, saved.AffHistoryQuota)
		})
	}
}

func TestRegistrationCountsLegacyNullCounter(t *testing.T) {
	setupUserAffiliateTest(t)
	inviter := creditSourceTestUser(t, "null-count-inviter", 0)
	require.NoError(t, DB.Model(&inviter).Update("aff_count", nil).Error)
	invitee := User{Username: "null-count-invitee"}
	require.NoError(t, invitee.Insert(inviter.Id))
	var saved User
	require.NoError(t, DB.First(&saved, inviter.Id).Error)
	assert.Equal(t, 1, saved.AffCount)
}

func TestFillUserAffCountsPreservesHistoryAndNeverWrites(t *testing.T) {
	setupUserAffiliateTest(t)
	inviter := creditSourceTestUser(t, "display-inviter", 200)
	historical := creditSourceTestUser(t, "historical-inviter", 300)
	require.NoError(t, DB.Model(&inviter).Updates(map[string]interface{}{"aff_quota": 50, "aff_history": 80}).Error)
	require.NoError(t, DB.Model(&historical).Update("aff_count", 9).Error)
	for index := 0; index < 3; index++ {
		invitee := User{Username: fmt.Sprintf("display-child-%d", index), AffCode: common.GetUUID(), InviterId: inviter.Id}
		if index == 1 {
			invitee.Status = common.UserStatusDisabled
		}
		if index == 2 {
			invitee.DeletedAt = gorm.DeletedAt{Time: time.Now(), Valid: true}
		}
		require.NoError(t, DB.Create(&invitee).Error)
	}
	// A corrupt self-reference is not an invitation; it must not inflate 3 to 4.
	require.NoError(t, DB.Model(&inviter).Update("inviter_id", inviter.Id).Error)
	require.NoError(t, DB.First(&inviter, inviter.Id).Error)
	require.NoError(t, DB.First(&historical, historical.Id).Error)
	users := []*User{&inviter, &historical, &inviter, nil, {}}
	for index := 0; index < 2; index++ {
		require.NoError(t, FillUserAffCounts(DB.Where("username = ?", "does-not-exist").Limit(1).Offset(20), users))
		assert.Equal(t, 3, inviter.AffCount)
		assert.Equal(t, 9, historical.AffCount)
		assert.Equal(t, 50, inviter.AffQuota)
		assert.Equal(t, 80, inviter.AffHistoryQuota)
		assert.Equal(t, 200, inviter.Quota)
	}
	var stored User
	require.NoError(t, DB.First(&stored, inviter.Id).Error)
	assert.Zero(t, stored.AffCount)
	assert.Equal(t, 50, stored.AffQuota)
	assert.Equal(t, 80, stored.AffHistoryQuota)
}

func TestFillUserAffCountsUsesCallerTransactionAndContext(t *testing.T) {
	setupUserAffiliateTest(t)
	inviter := creditSourceTestUser(t, "transaction-inviter", 0)
	tx := DB.Begin()
	require.NoError(t, tx.Error)
	defer tx.Rollback()
	require.NoError(t, tx.Create(&User{Username: "uncommitted-invitee", AffCode: common.GetUUID(), InviterId: inviter.Id}).Error)
	require.NoError(t, FillUserAffCounts(tx, []*User{&inviter}))
	assert.Equal(t, 1, inviter.AffCount)
	require.NoError(t, tx.Rollback().Error)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	inviter.AffCount = 0
	require.ErrorIs(t, FillUserAffCounts(DB.WithContext(ctx), []*User{&inviter}), context.Canceled)
	assert.Zero(t, inviter.AffCount)
	require.NoError(t, FillUserAffCounts(nil, []*User{nil, {}}))
	require.Error(t, FillUserAffCounts(nil, []*User{&inviter}))
}

func TestFillUserAffCountsBatchesLargeLists(t *testing.T) {
	setupUserAffiliateTest(t)
	inviter := creditSourceTestUser(t, "batch-inviter", 0)
	require.NoError(t, DB.Create(&User{Username: "batch-invitee", AffCode: common.GetUUID(), InviterId: inviter.Id}).Error)
	users := make([]*User, 1100)
	for index := range users {
		users[index] = &User{Id: inviter.Id + 1000 + index}
	}
	users[len(users)-1] = &inviter
	require.NoError(t, FillUserAffCounts(DB, users))
	assert.Equal(t, 1, inviter.AffCount)
	assert.Zero(t, users[0].AffCount)
}
