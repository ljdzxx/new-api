package model

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	CashbackPreview  = "preview"
	CashbackRunning  = "running"
	CashbackFinished = "finished"
)

type CashbackConditions struct {
	Start        int64    `json:"start"`
	End          int64    `json:"end"`
	MinimumQuota int64    `json:"minimum_quota"`
	RateBPS      int      `json:"rate_bps"`
	Groups       []string `json:"groups" gorm:"serializer:json;type:text"`
}

type CashbackBatch struct {
	Id                 int `json:"id"`
	CashbackConditions `gorm:"embedded"`
	// Only confirmed batches reserve their conditions. Multiple admins may preview independently.
	ExecutedKey   *string `json:"-" gorm:"type:varchar(64);uniqueIndex"`
	Status        string  `json:"status" gorm:"type:varchar(16);index"`
	OperatorId    int     `json:"operator_id"`
	ExecutedAt    int64   `json:"executed_at"`
	TotalCount    int     `json:"total_count"`
	ConsumedQuota int64   `json:"consumed_quota"`
	TotalQuota    int64   `json:"total_quota"`
	SuccessCount  int     `json:"success_count"`
	FailedCount   int     `json:"failed_count"`
	PaidQuota     int64   `json:"paid_quota"`
}

type CashbackItem struct {
	Id            int    `json:"id"`
	BatchId       int    `json:"batch_id" gorm:"uniqueIndex:idx_cashback_user;index:idx_cashback_pending"`
	UserId        int    `json:"user_id" gorm:"uniqueIndex:idx_cashback_user"`
	ConsumedQuota int64  `json:"consumed_quota"`
	CreditQuota   int64  `json:"credit_quota"`
	Status        string `json:"status" gorm:"type:varchar(16);index:idx_cashback_pending"`
	Error         string `json:"error" gorm:"type:text"`
	TradeNo       string `json:"trade_no" gorm:"type:varchar(80)"`
}

func (p *CashbackConditions) normalize() error {
	if p.Start < 0 || p.End <= p.Start {
		return errors.New("请选择有效的时间范围")
	}
	if p.MinimumQuota < 0 || p.RateBPS <= 0 || p.RateBPS > 10000 {
		return errors.New("最低消费或返现比例无效")
	}
	p.Groups = slices.Clone(p.Groups)
	for i, group := range p.Groups {
		p.Groups[i] = strings.TrimSpace(group)
		if p.Groups[i] == "" {
			return errors.New("令牌分组不能为空")
		}
	}
	slices.Sort(p.Groups)
	p.Groups = slices.Compact(p.Groups)
	if p.Groups == nil {
		p.Groups = []string{}
	}
	return nil
}

func (p CashbackConditions) key() (string, error) {
	data, err := common.Marshal(p)
	return fmt.Sprintf("%x", common.Sha256Raw(data)), err
}

func PreviewCashback(ctx context.Context, p CashbackConditions, operator int) (*CashbackBatch, error) {
	if err := p.normalize(); err != nil {
		return nil, err
	}
	key, err := p.key()
	if err != nil {
		return nil, err
	}
	db := DB.WithContext(ctx)
	var existing CashbackBatch
	if err := db.Where("executed_key = ?", key).Limit(1).Find(&existing).Error; err != nil {
		return nil, err
	}
	if existing.Id != 0 {
		return &existing, nil
	}

	// Aggregate in the log database, which can use a different SQL dialect and connection.
	var rows []struct {
		UserId   int
		NetQuota int64
	}
	net := "SUM(CASE WHEN type = ? THEN -quota ELSE quota END)"
	q := excludeChannelForwardPrecheckLogs(LOG_DB.WithContext(ctx).Table("logs")).
		Select("user_id, "+net+" AS net_quota", LogTypeRefund).
		Where("type IN ? AND created_at >= ? AND created_at < ? AND quota > 0 AND user_id > 0", []int{LogTypeConsume, LogTypeRefund}, p.Start, p.End).
		Where("NOT (user_id = 1 AND COALESCE(token_id, 0) = 0 AND COALESCE(content, '') = ? AND COALESCE(token_name, '') = ?)", "模型测试", "模型测试").
		Where("(other IS NULL OR (other NOT LIKE ? AND other NOT LIKE ?))", `%"violation_fee":true%`, `%"billing_unconfirmed":true%`)
	if len(p.Groups) > 0 {
		// Group identifiers are case-sensitive in the routing configuration.
		if LOG_DB.Dialector.Name() == "mysql" {
			q = q.Where("BINARY ? IN ?", clause.Column{Name: "group"}, p.Groups)
		} else {
			q = q.Where(map[string]interface{}{"group": p.Groups})
		}
	}
	if err := q.Group("user_id").Having(net+" >= ?", LogTypeRefund, p.MinimumQuota).Scan(&rows).Error; err != nil {
		return nil, err
	}

	batch := &CashbackBatch{CashbackConditions: p, Status: CashbackPreview, OperatorId: operator}
	rate := decimal.New(int64(p.RateBPS), -4)
	err = db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(batch).Error; err != nil {
			return err
		}
		for chunk := range slices.Chunk(rows, 100) {
			ids := make([]int, 0, len(chunk))
			for _, row := range chunk {
				ids = append(ids, row.UserId)
			}
			var eligible []int
			if err := tx.Model(&User{}).Where("id IN ?", ids).Pluck("id", &eligible).Error; err != nil {
				return err
			}
			slices.Sort(eligible)
			items := make([]CashbackItem, 0, len(chunk))
			for _, row := range chunk {
				if _, ok := slices.BinarySearch(eligible, row.UserId); !ok {
					continue
				}
				requested := decimal.NewFromInt(row.NetQuota).Mul(rate)
				rounded, clamp := common.QuotaFromDecimalChecked(requested)
				credit := int64(rounded)
				if clamp != nil {
					// Keep the original budget for audit. The strict conversion at payout rejects this item.
					// A rate of at most 100% bounds this reporting value by the int64 net spend.
					credit = requested.Round(0).IntPart()
				}
				if credit <= 0 {
					continue
				}
				if batch.ConsumedQuota > math.MaxInt64-row.NetQuota {
					return errors.New("批次消费额超出存储范围")
				}
				batch.ConsumedQuota += row.NetQuota
				batch.TotalQuota += credit
				batch.TotalCount++
				items = append(items, CashbackItem{BatchId: batch.Id, UserId: row.UserId, ConsumedQuota: row.NetQuota, CreditQuota: credit, Status: "pending"})
			}
			if len(items) > 0 {
				if err := tx.Create(&items).Error; err != nil {
					return err
				}
			}
		}
		return tx.Save(batch).Error
	})
	return batch, err
}

func overlappingCashbacks(tx *gorm.DB, batch *CashbackBatch) ([]int, error) {
	var candidates []CashbackBatch
	err := tx.Select("id", "groups").Where("executed_key IS NOT NULL AND id <> ?", batch.Id).
		Where(clause.Lt{Column: clause.Column{Name: "start"}, Value: batch.End}).
		Where(clause.Gt{Column: clause.Column{Name: "end"}, Value: batch.Start}).Order("id").Find(&candidates).Error
	ids := []int{}
	for _, c := range candidates {
		if len(c.Groups) == 0 || len(batch.Groups) == 0 || slices.ContainsFunc(c.Groups, func(g string) bool { return slices.Contains(batch.Groups, g) }) {
			ids = append(ids, c.Id)
		}
	}
	return ids, err
}

func CashbackOverlaps(batch *CashbackBatch) ([]int, error) { return overlappingCashbacks(DB, batch) }

func StartCashback(id, operator int, acknowledged []int) (*CashbackBatch, error) {
	var batch CashbackBatch
	err := DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.First(&batch, id).Error; err != nil {
			return err
		}
		if batch.Status != CashbackPreview {
			return nil
		}
		key, err := batch.CashbackConditions.key()
		if err != nil {
			return err
		}
		var existing CashbackBatch
		if err := tx.Where("executed_key = ?", key).Limit(1).Find(&existing).Error; err != nil {
			return err
		}
		if existing.Id != 0 {
			batch = existing
			return nil
		}
		if batch.TotalCount == 0 {
			return errors.New("没有符合条件的用户")
		}
		overlaps, err := overlappingCashbacks(tx, &batch)
		if err != nil {
			return err
		}
		if !slices.Equal(overlaps, acknowledged) {
			return errors.New("重叠返现批次已变化，请重新查询并确认")
		}
		batch.Status = CashbackRunning
		batch.ExecutedKey = &key
		batch.OperatorId = operator
		batch.ExecutedAt = common.GetTimestamp()
		return tx.Save(&batch).Error
	}, &sql.TxOptions{Isolation: sql.LevelSerializable}) // Concurrent confirmations must see each other's overlapping batches or abort.
	return &batch, err
}

func GetCashback(id int) (*CashbackBatch, error) {
	var batch CashbackBatch
	err := DB.First(&batch, id).Error
	return &batch, err
}

func RecentCashbacks() ([]CashbackBatch, error) {
	var batches []CashbackBatch
	err := DB.Where("executed_key IS NOT NULL").Order("executed_at DESC, id DESC").Limit(50).Find(&batches).Error
	return batches, err
}

func CashbackFailures(id int) ([]CashbackItem, error) {
	var items []CashbackItem
	err := DB.Where("batch_id = ? AND status = ?", id, "failed").Order("id").Limit(50).Find(&items).Error
	return items, err
}

func RetryCashback(id int) error {
	return DB.Transaction(func(tx *gorm.DB) error {
		r := tx.Model(&CashbackBatch{}).Where("id = ? AND status = ? AND failed_count > 0", id, CashbackFinished).
			Updates(map[string]interface{}{"status": CashbackRunning, "failed_count": 0})
		if r.Error != nil {
			return r.Error
		}
		if r.RowsAffected == 0 {
			return errors.New("没有可重试的失败记录")
		}
		return tx.Model(&CashbackItem{}).Where("batch_id = ? AND status = ?", id, "failed").
			Updates(map[string]interface{}{"status": "pending", "error": ""}).Error
	})
}

func RunningCashbackIDs() ([]int, error) {
	var ids []int
	err := DB.Model(&CashbackBatch{}).Where("status = ?", CashbackRunning).Order("id").Pluck("id", &ids).Error
	return ids, err
}

func PendingCashbackItems(id int) ([]CashbackItem, error) {
	var items []CashbackItem
	err := DB.Where("batch_id = ? AND status = ?", id, "pending").Order("id").Limit(100).Find(&items).Error
	return items, err
}

func finishCashbackItem(tx *gorm.DB, item CashbackItem, success bool) error {
	counter := "failed_count"
	updates := map[string]interface{}{}
	if success {
		counter = "success_count"
		updates["paid_quota"] = gorm.Expr("paid_quota + ?", item.CreditQuota)
	}
	// MySQL evaluates SET assignments left to right. Update the status *after* the counters in a separate statement.
	updates[counter] = gorm.Expr(counter + " + 1")
	q := tx.Model(&CashbackBatch{}).Where("id = ?", item.BatchId)
	if err := q.Updates(updates).Error; err != nil {
		return err
	}
	return tx.Model(&CashbackBatch{}).Where("id = ? AND success_count + failed_count = total_count", item.BatchId).Update("status", CashbackFinished).Error
}

func CreditCashbackItem(item CashbackItem) error {
	paid := false
	err := DB.Transaction(func(tx *gorm.DB) error {
		trade := fmt.Sprintf("CASHBACK-%d-%d", item.BatchId, item.UserId)
		var batch CashbackBatch
		if err := lockForUpdate(tx).Select("id", "status").First(&batch, item.BatchId).Error; err != nil {
			return err
		}
		if batch.Status != CashbackRunning {
			return nil
		}
		claim := tx.Model(&CashbackItem{}).Where("id = ? AND batch_id = ? AND status = ?", item.Id, batch.Id, "pending").
			Updates(map[string]interface{}{"status": "success", "trade_no": trade})
		if claim.Error != nil || claim.RowsAffected == 0 {
			return claim.Error
		}
		credit, err := common.QuotaFromDecimalStrict(decimal.NewFromInt(item.CreditQuota))
		if err != nil || credit <= 0 {
			return errors.New("单笔返现额度超出存储范围")
		}
		result := tx.Model(&User{}).Where("id = ? AND quota <= ?", item.UserId, common.MaxWalletQuota-credit).UpdateColumn("quota", gorm.Expr("quota + ?", credit))
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return errors.New("用户已删除或余额超出存储范围")
		}
		now := common.GetTimestamp()
		order := TopUp{
			UserId:          item.UserId,
			Amount:          quotaToTopUpAmount(credit),
			BonusQuota:      credit,
			CreditQuota:     credit,
			TradeNo:         trade,
			PaymentMethod:   PaymentMethodGift,
			PaymentProvider: PaymentProviderPromotion,
			CreateTime:      now,
			CompleteTime:    now,
			Status:          common.TopUpStatusSuccess,
		}
		if err := tx.Create(&order).Error; err != nil {
			return err
		}
		paid = true
		return finishCashbackItem(tx, item, true)
	})
	if err == nil && paid {
		if e := invalidateUserCache(item.UserId); e != nil {
			common.SysError(e.Error())
		}
	}
	return err
}

func FailCashbackItem(item CashbackItem, reason string) error {
	return DB.Transaction(func(tx *gorm.DB) error {
		r := tx.Model(&CashbackItem{}).Where("id = ? AND status = ?", item.Id, "pending").Updates(map[string]interface{}{"status": "failed", "error": reason})
		if r.Error != nil || r.RowsAffected == 0 {
			return r.Error
		}
		return finishCashbackItem(tx, item, false)
	})
}
