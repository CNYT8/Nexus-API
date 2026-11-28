package model

import (
	"errors"
	"math"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"gorm.io/gorm"
)

// inviteUserTx records one invitation inside the new user's creation transaction.
// Counting the relationship is independent of registration reward settings.
func inviteUserTx(tx *gorm.DB, inviterID, inviteeID int) error {
	if inviterID == 0 {
		return nil
	}
	if tx == nil || inviterID < 0 || inviteeID <= 0 || inviterID == inviteeID {
		return errors.New("invalid registration invitation")
	}
	var inviter User
	if err := lockForUpdate(tx).Select("id").First(&inviter, inviterID).Error; err != nil {
		return err
	}
	updates := map[string]interface{}{
		"aff_count": gorm.Expr("COALESCE(aff_count, 0) + ?", 1),
	}
	if operation_setting.IsPaymentComplianceConfirmed() && common.QuotaForInviter > 0 {
		updates["aff_quota"] = gorm.Expr("aff_quota + ?", common.QuotaForInviter)
		updates["aff_history"] = gorm.Expr("aff_history + ?", common.QuotaForInviter)
	}
	// The existing column is SQL INT on MySQL/PostgreSQL; reject overflow on
	// every dialect so the enclosing registration transaction can roll back.
	result := tx.Model(&User{}).Where("id = ? AND COALESCE(aff_count, 0) < ?", inviterID, math.MaxInt32).Updates(updates)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return errors.New("invitation counter update failed")
	}
	return nil
}

// FillUserAffCounts fills display counts without repairing stored counters or
// granting rewards. Historical counters can include users since hard-deleted,
// so existing relationships (including soft-deleted users) are a lower bound.
// Uncounted invitations whose user rows were hard-deleted cannot be recovered.
// Use this on display reads only, never on authentication/cache lookup paths.
func FillUserAffCounts(db *gorm.DB, users []*User) error {
	ids := make([]int, 0, len(users))
	seen := make(map[int]bool, len(users))
	for _, user := range users {
		if user != nil && user.Id > 0 && !seen[user.Id] {
			ids = append(ids, user.Id)
			seen[user.Id] = true
		}
	}
	if len(ids) == 0 {
		return nil
	}
	if db == nil {
		return errors.New("missing database for invitation counts")
	}

	counts := make(map[int]int, len(ids))
	// Start fresh statements while preserving the caller's transaction/context;
	// search filters and pagination must never filter the invited users.
	base := db.Session(&gorm.Session{NewDB: true})
	const batchSize = 256
	for start := 0; start < len(ids); start += batchSize {
		end := min(start+batchSize, len(ids))
		var rows []struct {
			InviterID   int `gorm:"column:inviter_id"`
			InviteCount int `gorm:"column:invite_count"`
		}
		if err := base.Unscoped().Model(&User{}).
			Select("inviter_id, COUNT(*) AS invite_count").
			Where("inviter_id IN ?", ids[start:end]).
			Where("id <> inviter_id").
			Group("inviter_id").Scan(&rows).Error; err != nil {
			return err
		}
		for _, row := range rows {
			counts[row.InviterID] = row.InviteCount
		}
	}
	// Only publish the projection after every batch succeeds.
	for _, user := range users {
		if user != nil && user.Id > 0 {
			user.AffCount = max(user.AffCount, counts[user.Id])
		}
	}
	return nil
}
