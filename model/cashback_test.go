package model

import (
	"context"
	"fmt"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestCashbackPreviewAndPayment(t *testing.T) {
	oldDB, oldLogs, oldRedis, oldSQLite := DB, LOG_DB, common.RedisEnabled, common.UsingSQLite
	t.Cleanup(func() { DB, LOG_DB, common.RedisEnabled, common.UsingSQLite = oldDB, oldLogs, oldRedis, oldSQLite })
	common.RedisEnabled, common.UsingSQLite = false, true
	open := func() *gorm.DB {
		db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
		require.NoError(t, err)
		conn, err := db.DB()
		require.NoError(t, err)
		conn.SetMaxOpenConns(1)
		t.Cleanup(func() { _ = conn.Close() })
		return db
	}
	DB, LOG_DB = open(), open()
	require.NoError(t, DB.AutoMigrate(&CashbackBatch{}, &CashbackItem{}, &TopUp{}, &User{}))
	require.NoError(t, LOG_DB.AutoMigrate(&Log{}))
	require.NoError(t, DB.Create(&[]User{
		{Id: 1, Username: "alice", AffCode: "alice", Quota: 10},
		{Id: 2, Username: "bob", AffCode: "bob", Quota: common.MaxWalletQuota},
		{Id: 3, Username: "carol", AffCode: "carol", Quota: 1},
	}).Error)
	require.NoError(t, LOG_DB.Create(&[]Log{
		{UserId: 1, Type: LogTypeConsume, Quota: 80, Group: "a", TokenId: 8, CreatedAt: 100},
		{UserId: 1, Type: LogTypeConsume, Quota: 30, Group: "b", TokenId: 9, CreatedAt: 150, Other: `{"billing_source":"subscription"}`},
		{UserId: 1, Type: LogTypeRefund, Quota: 10, Group: "b", CreatedAt: 199},
		{UserId: 1, Type: LogTypeConsume, Quota: 1000, Group: "b", CreatedAt: 200},
		{UserId: 1, Type: LogTypeConsume, Quota: 1000, Group: "a", CreatedAt: 100, TokenName: "模型测试", Content: "模型测试"},
		{UserId: 1, Type: LogTypeConsume, Quota: 1000, Group: "a", CreatedAt: 100, Other: `{"channel_forward_precheck":true}`},
		{UserId: 1, Type: LogTypeConsume, Quota: 1000, Group: "a", CreatedAt: 100, Other: `{"violation_fee":true}`},
		{UserId: 1, Type: LogTypeConsume, Quota: 1000, Group: "a", CreatedAt: 100, Other: `{"billing_unconfirmed":true}`},
		{UserId: 2, Type: LogTypeConsume, Quota: 101, Group: "a", CreatedAt: 100},
		{UserId: 3, Type: LogTypeConsume, Quota: 99, Group: "b", CreatedAt: 100},
		{UserId: 3, Type: LogTypeConsume, Quota: 30, Group: "c", CreatedAt: 100},
		{UserId: 9, Type: LogTypeConsume, Quota: 1000, Group: "a", CreatedAt: 100},
	}).Error)
	p := CashbackConditions{Start: 100, End: 200, MinimumQuota: 100, RateBPS: 5000, Groups: []string{"b", "a", "b"}}
	preview := func(p CashbackConditions) *CashbackBatch {
		b, err := PreviewCashback(context.Background(), p, 1)
		require.NoError(t, err)
		return b
	}
	b := preview(p)
	require.Equal(t, 2, b.TotalCount)
	require.Equal(t, int64(201), b.ConsumedQuota)
	require.Equal(t, int64(101), b.TotalQuota)
	running, err := RunningCashbackIDs()
	require.NoError(t, err)
	require.Empty(t, running)
	drafts, err := PendingCashbackItems(b.Id)
	require.NoError(t, err)
	require.NoError(t, CreditCashbackItem(drafts[0]))
	var orderCount int64
	require.NoError(t, DB.Model(&TopUp{}).Count(&orderCount).Error)
	require.Zero(t, orderCount)
	second := preview(p)
	require.NoError(t, LOG_DB.Create(&Log{UserId: 1, Type: LogTypeConsume, Quota: 40, Group: "a", CreatedAt: 155}).Error)
	started, err := StartCashback(b.Id, 1, nil)
	require.NoError(t, err)
	require.Equal(t, b.TotalQuota, started.TotalQuota)
	same, err := StartCashback(second.Id, 2, nil)
	require.NoError(t, err)
	require.Equal(t, b.Id, same.Id)
	require.Equal(t, b.Id, preview(p).Id)
	p.Groups = nil
	overlap := preview(p)
	ids, err := CashbackOverlaps(overlap)
	require.NoError(t, err)
	require.Equal(t, []int{b.Id}, ids)
	_, err = StartCashback(overlap.Id, 1, nil)
	require.Error(t, err)
	p.Groups = []string{"c"}
	disjoint := preview(p)
	ids, err = CashbackOverlaps(disjoint)
	require.NoError(t, err)
	require.Empty(t, ids)
	items, err := PendingCashbackItems(b.Id)
	require.NoError(t, err)
	require.Len(t, items, 2)
	for _, item := range items {
		err := CreditCashbackItem(item)
		if item.UserId == 2 {
			require.EqualError(t, err, "用户已删除或余额超出存储范围")
			require.NoError(t, FailCashbackItem(item, err.Error()))
		} else {
			require.NoError(t, err)
			require.NoError(t, CreditCashbackItem(item))
		}
	}
	progress, err := GetCashback(b.Id)
	require.NoError(t, err)
	require.Equal(t, CashbackFinished, progress.Status)
	require.Equal(t, 1, progress.FailedCount)
	require.Equal(t, int64(50), progress.PaidQuota)
	var user User
	require.NoError(t, DB.First(&user, 1).Error)
	require.Equal(t, 60, user.Quota)
	var orders []TopUp
	require.NoError(t, DB.Find(&orders).Error)
	require.Len(t, orders, 1)
	require.Equal(t, 50, orders[0].CreditQuota)
	require.Equal(t, float64(0), orders[0].Money)
	require.Equal(t, PaymentProviderPromotion, orders[0].PaymentProvider)
	require.Equal(t, PaymentMethodGift, orders[0].PaymentMethod)
	require.NoError(t, DB.Model(&User{}).Where("id = ?", 2).UpdateColumn("quota", 0).Error)
	require.NoError(t, RetryCashback(b.Id))
	items, err = PendingCashbackItems(b.Id)
	require.NoError(t, err)
	require.Len(t, items, 1)
	require.Equal(t, 2, items[0].UserId)
	// A failed order insert must roll back both the balance increment and the item claim.
	conflict := TopUp{TradeNo: fmt.Sprintf("CASHBACK-%d-2", b.Id)}
	require.NoError(t, DB.Create(&conflict).Error)
	require.Error(t, CreditCashbackItem(items[0]))
	var bob User
	require.NoError(t, DB.First(&bob, 2).Error)
	require.Zero(t, bob.Quota)
	require.NoError(t, DB.Delete(&conflict).Error)
	require.NoError(t, CreditCashbackItem(items[0]))
	progress, err = GetCashback(b.Id)
	require.NoError(t, err)
	require.Equal(t, progress.TotalQuota, progress.PaidQuota)
	require.Equal(t, 2, progress.SuccessCount)
	require.Equal(t, 0, progress.FailedCount)
	_, err = StartCashback(overlap.Id, 1, []int{b.Id})
	require.NoError(t, err)

	require.NoError(t, LOG_DB.Create(&[]Log{
		{UserId: 1, Type: LogTypeConsume, Quota: common.MaxQuota, CreatedAt: 300},
		{UserId: 1, Type: LogTypeConsume, Quota: 1, CreatedAt: 301},
	}).Error)
	oversized := preview(CashbackConditions{Start: 300, End: 302, RateBPS: 10000})
	require.Equal(t, int64(common.MaxQuota)+1, oversized.TotalQuota)
	_, err = StartCashback(oversized.Id, 1, nil)
	require.NoError(t, err)
	items, err = PendingCashbackItems(oversized.Id)
	require.NoError(t, err)
	require.Len(t, items, 1)
	require.EqualError(t, CreditCashbackItem(items[0]), "单笔返现额度超出存储范围")
}
