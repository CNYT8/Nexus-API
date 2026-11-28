package controller

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/membership_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

type userAffiliateControllerResponse struct {
	Success bool            `json:"success"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data"`
}

type userAffiliateControllerEndpoint struct {
	name      string
	handler   gin.HandlerFunc
	paginated bool
}

func userAffiliateControllerEndpoints() []userAffiliateControllerEndpoint {
	return []userAffiliateControllerEndpoint{
		{name: "list", handler: GetAllUsers, paginated: true},
		{name: "search", handler: SearchUsers, paginated: true},
		{name: "detail", handler: GetUser},
		{name: "self", handler: GetSelf},
	}
}

func setupUserAffiliateControllerTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	oldMode := gin.Mode()
	oldMembershipEnabled := membership_setting.GetMembershipSetting().Enabled
	oldTranslate := common.TranslateMessage
	oldLogMetaDB := model.LogMetaDB
	oldLogSQLType := common.LogSqlType
	oldUsingClickHouse := common.UsingClickHouse
	t.Cleanup(func() {
		gin.SetMode(oldMode)
		membership_setting.GetMembershipSetting().Enabled = oldMembershipEnabled
		common.TranslateMessage = oldTranslate
		model.LogMetaDB = oldLogMetaDB
		common.LogSqlType = oldLogSQLType
		common.UsingClickHouse = oldUsingClickHouse
	})
	setupOAuthLegacyBindingControllerTestDB(t)
	membership_setting.GetMembershipSetting().Enabled = false
	common.TranslateMessage = func(_ *gin.Context, key string, _ ...map[string]any) string {
		return key
	}
	// Reuse the in-memory pool to initialize quoted columns for group searches.
	// An empty log DSN avoids opening another database or running migrations.
	t.Setenv("LOG_SQL_DSN", "")
	require.NoError(t, model.InitLogDB())
	db := model.DB
	require.NoError(t, db.AutoMigrate(&model.UserMembership{}))
	return db
}

func seedUserAffiliateControllerUsers(t *testing.T, db *gorm.DB, storedCount int) model.User {
	t.Helper()
	users := []model.User{
		{Id: 367, Username: "affiliate-owner", AffCode: "affiliate-owner", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Group: "vip", AffCount: storedCount, AffQuota: 17, AffHistoryQuota: 29, Quota: 41, Remark: "private admin remark"},
		{Id: 100, Username: "affiliate-peer", AffCode: "affiliate-peer", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Group: "vip"},
		{Id: 401, Username: "invitee-active", AffCode: "invitee-active", InviterId: 367, Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Group: "default"},
		{Id: 402, Username: "invitee-disabled", AffCode: "invitee-disabled", InviterId: 367, Role: common.RoleAdminUser, Status: common.UserStatusDisabled, Group: "default"},
		{Id: 403, Username: "invitee-deleted", AffCode: "invitee-deleted", InviterId: 367, Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Group: "default"},
		{Id: 404, Username: "other-inviter-child", AffCode: "other-inviter-child", InviterId: 100, Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Group: "default"},
	}
	// Direct inserts reproduce a legacy relationship whose counter was missed;
	// registration itself must not repair the fixture before the read occurs.
	require.NoError(t, db.Create(&users).Error)
	require.NoError(t, db.Delete(&users[4]).Error)
	require.NoError(t, db.Create(&[]model.UserMembership{
		{UserId: 367, TierId: "affiliate-tier", Source: model.MembershipSourceManual},
		{UserId: 100, TierId: "affiliate-tier", Source: model.MembershipSourceManual},
	}).Error)
	return users[0]
}

func runUserAffiliateControllerRequest(t *testing.T, endpoint userAffiliateControllerEndpoint, id, role int, requestContext context.Context) userAffiliateControllerResponse {
	t.Helper()
	target := "/api/user/self"
	switch endpoint.name {
	case "list":
		target = "/api/user/?p=2&page_size=1&sort_by=id&sort_order=asc"
	case "search":
		target = fmt.Sprintf("/api/user/search?keyword=affiliate-&group=vip&membership_tier_id=affiliate-tier&role=%d&status=%d&p=2&page_size=1&sort_by=id&sort_order=asc", common.RoleCommonUser, common.UserStatusEnabled)
	case "detail":
		target = fmt.Sprintf("/api/user/%d", id)
	}
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodGet, target, nil).WithContext(requestContext)
	ctx.Params = gin.Params{{Key: "id", Value: fmt.Sprint(id)}}
	ctx.Set("id", id)
	ctx.Set("role", role)
	endpoint.handler(ctx)
	require.Equal(t, http.StatusOK, recorder.Code)
	var response userAffiliateControllerResponse
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &response))
	return response
}

func readUserAffiliateControllerSnapshot(t *testing.T, db *gorm.DB) []model.User {
	t.Helper()
	var users []model.User
	require.NoError(t, db.Unscoped().Order("id ASC").Find(&users).Error)
	return users
}

func TestUserAffiliateDisplayEndpointsPreserveStoredAccounting(t *testing.T) {
	for _, tc := range []struct {
		name         string
		storedCount  int
		displayCount int
	}{
		{name: "legacy_relationships", storedCount: 0, displayCount: 3},
		{name: "historical_count", storedCount: 9, displayCount: 9},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := setupUserAffiliateControllerTestDB(t)
			owner := seedUserAffiliateControllerUsers(t, db, tc.storedCount)
			before := readUserAffiliateControllerSnapshot(t, db)
			for _, endpoint := range userAffiliateControllerEndpoints() {
				t.Run(endpoint.name, func(t *testing.T) {
					role := common.RoleRootUser
					if endpoint.name == "self" {
						role = owner.Role
					}
					// Repeated reads must neither persist the projection nor replay rewards.
					for range 2 {
						response := runUserAffiliateControllerRequest(t, endpoint, owner.Id, role, context.Background())
						require.True(t, response.Success, response.Message)
						var displayed model.User
						if endpoint.paginated {
							var page struct {
								Page     int          `json:"page"`
								PageSize int          `json:"page_size"`
								Total    int          `json:"total"`
								Items    []model.User `json:"items"`
							}
							require.NoError(t, json.Unmarshal(response.Data, &page))
							require.Equal(t, 2, page.Page)
							require.Equal(t, 1, page.PageSize)
							if endpoint.name == "search" {
								require.Equal(t, 2, page.Total)
							} else {
								require.Equal(t, len(before), page.Total)
							}
							require.Len(t, page.Items, 1)
							displayed = page.Items[0]
						} else {
							require.NoError(t, json.Unmarshal(response.Data, &displayed))
						}
						require.Equal(t, owner.Id, displayed.Id)
						require.Equal(t, tc.displayCount, displayed.AffCount)
						require.Equal(t, owner.AffQuota, displayed.AffQuota)
						require.Equal(t, owner.AffHistoryQuota, displayed.AffHistoryQuota)
						require.Equal(t, owner.Quota, displayed.Quota)
						if endpoint.name == "self" {
							require.Empty(t, displayed.Remark)
						}
						require.Equal(t, before, readUserAffiliateControllerSnapshot(t, db))
					}
				})
			}
		})
	}
}

func failUserAffiliateControllerAggregation(t *testing.T, db *gorm.DB) (error, *int) {
	t.Helper()
	failure := errors.New("injected invitation aggregate failure")
	calls := 0
	const callback = "test:user-affiliate-aggregation-failure"
	// GORM Scan uses the Row callback chain. Restrict the injected failure to
	// grouped user queries so the initial user read and list total still work.
	require.NoError(t, db.Callback().Row().Before("gorm:row").Register(callback, func(tx *gorm.DB) {
		if tx.Statement.Table != "users" {
			return
		}
		if _, grouped := tx.Statement.Clauses["GROUP BY"]; grouped {
			calls++
			tx.AddError(failure)
		}
	}))
	t.Cleanup(func() {
		require.NoError(t, db.Callback().Row().Remove(callback))
	})
	return failure, &calls
}

func TestUserAffiliateDisplayEndpointsPropagateAggregationErrors(t *testing.T) {
	for _, endpoint := range userAffiliateControllerEndpoints() {
		t.Run(endpoint.name, func(t *testing.T) {
			db := setupUserAffiliateControllerTestDB(t)
			owner := seedUserAffiliateControllerUsers(t, db, 0)
			before := readUserAffiliateControllerSnapshot(t, db)
			failure, calls := failUserAffiliateControllerAggregation(t, db)
			response := runUserAffiliateControllerRequest(t, endpoint, owner.Id, common.RoleRootUser, context.Background())
			require.Equal(t, 1, *calls)
			require.False(t, response.Success)
			require.Equal(t, failure.Error(), response.Message)
			require.Empty(t, response.Data, "an aggregate failure must not return a stale count as successful data")
			require.Equal(t, before, readUserAffiliateControllerSnapshot(t, db))
		})
	}
}

func TestUserAffiliateDetailChecksPermissionBeforeAggregation(t *testing.T) {
	db := setupUserAffiliateControllerTestDB(t)
	owner := seedUserAffiliateControllerUsers(t, db, 0)
	before := readUserAffiliateControllerSnapshot(t, db)
	_, calls := failUserAffiliateControllerAggregation(t, db)
	response := runUserAffiliateControllerRequest(t, userAffiliateControllerEndpoint{name: "detail", handler: GetUser}, owner.Id, owner.Role, context.Background())
	require.False(t, response.Success)
	require.Equal(t, i18n.MsgUserNoPermissionSameLevel, response.Message)
	require.Empty(t, response.Data)
	require.Zero(t, *calls, "unauthorized detail requests must stop before invitation aggregation")
	require.Equal(t, before, readUserAffiliateControllerSnapshot(t, db))
}

func TestUserAffiliateSingleUserEndpointsRespectRequestCancellation(t *testing.T) {
	for _, endpoint := range userAffiliateControllerEndpoints() {
		if endpoint.paginated {
			continue
		}
		t.Run(endpoint.name, func(t *testing.T) {
			db := setupUserAffiliateControllerTestDB(t)
			owner := seedUserAffiliateControllerUsers(t, db, 0)
			before := readUserAffiliateControllerSnapshot(t, db)
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			response := runUserAffiliateControllerRequest(t, endpoint, owner.Id, common.RoleRootUser, ctx)
			require.False(t, response.Success)
			require.Equal(t, context.Canceled.Error(), response.Message)
			require.Empty(t, response.Data)
			require.Equal(t, before, readUserAffiliateControllerSnapshot(t, db))
		})
	}
}
