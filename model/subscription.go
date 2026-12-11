package model

import (
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/cachex"
	"github.com/samber/hot"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

// Subscription duration units
const (
	SubscriptionDurationYear   = "year"
	SubscriptionDurationMonth  = "month"
	SubscriptionDurationWeek   = "week"
	SubscriptionDurationDay    = "day"
	SubscriptionDurationHour   = "hour"
	SubscriptionDurationCustom = "custom"
)

// Subscription quota reset period
const (
	SubscriptionResetNever   = "never"
	SubscriptionResetDaily   = "daily"
	SubscriptionResetWeekly  = "weekly"
	SubscriptionResetMonthly = "monthly"
	SubscriptionResetCustom  = "custom"
)

var (
	ErrSubscriptionOrderNotFound      = errors.New("subscription order not found")
	ErrSubscriptionOrderStatusInvalid = errors.New("subscription order status invalid")
)

const SubscriptionOrderStatusInvalidated = "invalidated"

const (
	subscriptionPlanCacheNamespace     = "new-api:subscription_plan:v1"
	subscriptionPlanInfoCacheNamespace = "new-api:subscription_plan_info:v1"
)

var (
	subscriptionPlanCacheOnce     sync.Once
	subscriptionPlanInfoCacheOnce sync.Once

	subscriptionPlanCache     *cachex.HybridCache[SubscriptionPlan]
	subscriptionPlanInfoCache *cachex.HybridCache[SubscriptionPlanInfo]
)

func subscriptionPlanCacheTTL() time.Duration {
	ttlSeconds := common.GetEnvOrDefault("SUBSCRIPTION_PLAN_CACHE_TTL", 300)
	if ttlSeconds <= 0 {
		ttlSeconds = 300
	}
	return time.Duration(ttlSeconds) * time.Second
}

func subscriptionPlanInfoCacheTTL() time.Duration {
	ttlSeconds := common.GetEnvOrDefault("SUBSCRIPTION_PLAN_INFO_CACHE_TTL", 120)
	if ttlSeconds <= 0 {
		ttlSeconds = 120
	}
	return time.Duration(ttlSeconds) * time.Second
}

func subscriptionPlanCacheCapacity() int {
	capacity := common.GetEnvOrDefault("SUBSCRIPTION_PLAN_CACHE_CAP", 5000)
	if capacity <= 0 {
		capacity = 5000
	}
	return capacity
}

func subscriptionPlanInfoCacheCapacity() int {
	capacity := common.GetEnvOrDefault("SUBSCRIPTION_PLAN_INFO_CACHE_CAP", 10000)
	if capacity <= 0 {
		capacity = 10000
	}
	return capacity
}

func getSubscriptionPlanCache() *cachex.HybridCache[SubscriptionPlan] {
	subscriptionPlanCacheOnce.Do(func() {
		ttl := subscriptionPlanCacheTTL()
		subscriptionPlanCache = cachex.NewHybridCache[SubscriptionPlan](cachex.HybridCacheConfig[SubscriptionPlan]{
			Namespace: cachex.Namespace(subscriptionPlanCacheNamespace),
			Redis:     common.RDB,
			RedisEnabled: func() bool {
				return common.RedisEnabled && common.RDB != nil
			},
			RedisCodec: cachex.JSONCodec[SubscriptionPlan]{},
			Memory: func() *hot.HotCache[string, SubscriptionPlan] {
				return hot.NewHotCache[string, SubscriptionPlan](hot.LRU, subscriptionPlanCacheCapacity()).
					WithTTL(ttl).
					WithJanitor().
					Build()
			},
		})
	})
	return subscriptionPlanCache
}

func getSubscriptionPlanInfoCache() *cachex.HybridCache[SubscriptionPlanInfo] {
	subscriptionPlanInfoCacheOnce.Do(func() {
		ttl := subscriptionPlanInfoCacheTTL()
		subscriptionPlanInfoCache = cachex.NewHybridCache[SubscriptionPlanInfo](cachex.HybridCacheConfig[SubscriptionPlanInfo]{
			Namespace: cachex.Namespace(subscriptionPlanInfoCacheNamespace),
			Redis:     common.RDB,
			RedisEnabled: func() bool {
				return common.RedisEnabled && common.RDB != nil
			},
			RedisCodec: cachex.JSONCodec[SubscriptionPlanInfo]{},
			Memory: func() *hot.HotCache[string, SubscriptionPlanInfo] {
				return hot.NewHotCache[string, SubscriptionPlanInfo](hot.LRU, subscriptionPlanInfoCacheCapacity()).
					WithTTL(ttl).
					WithJanitor().
					Build()
			},
		})
	})
	return subscriptionPlanInfoCache
}

func subscriptionPlanCacheKey(id int) string {
	if id <= 0 {
		return ""
	}
	return strconv.Itoa(id)
}

func InvalidateSubscriptionPlanCache(planId int) {
	if planId <= 0 {
		return
	}
	cache := getSubscriptionPlanCache()
	_, _ = cache.DeleteMany([]string{subscriptionPlanCacheKey(planId)})
	infoCache := getSubscriptionPlanInfoCache()
	_ = infoCache.Purge()
}

// Subscription plan
type SubscriptionPlan struct {
	Id int `json:"id"`

	Title    string `json:"title" gorm:"type:varchar(128);not null"`
	Subtitle string `json:"subtitle" gorm:"type:varchar(255);default:''"`

	// Display money amount (follow existing code style: float64 for money)
	PriceAmount float64 `json:"price_amount" gorm:"type:decimal(10,6);not null;default:0"`
	Currency    string  `json:"currency" gorm:"type:varchar(8);not null;default:'USD'"`

	DurationUnit  string `json:"duration_unit" gorm:"type:varchar(16);not null;default:'month'"`
	DurationValue int    `json:"duration_value" gorm:"type:int;not null;default:1"`
	CustomSeconds int64  `json:"custom_seconds" gorm:"type:bigint;not null;default:0"`

	Enabled   bool `json:"enabled" gorm:"default:true"`
	SortOrder int  `json:"sort_order" gorm:"type:int;default:0"`

	AllowBalancePay *bool `json:"allow_balance_pay" gorm:"default:true"`

	StripePriceId  string `json:"stripe_price_id" gorm:"type:varchar(128);default:''"`
	CreemProductId string `json:"creem_product_id" gorm:"type:varchar(128);default:''"`
	MallLink       string `json:"mall_link" gorm:"type:varchar(2048);default:''"`

	// Max purchases per user (0 = unlimited)
	MaxPurchasePerUser int `json:"max_purchase_per_user" gorm:"type:int;default:0"`

	// Upgrade user group after purchase (empty = no change)
	UpgradeGroup string `json:"upgrade_group" gorm:"type:varchar(64);default:''"`

	// AllowedGroups is a comma-separated group allowlist. Empty means unlimited.
	AllowedGroups string `json:"allowed_groups" gorm:"type:text"`

	// Total quota (amount in quota units, 0 = unlimited)
	TotalAmount int64 `json:"total_amount" gorm:"type:bigint;not null;default:0"`

	// Quota reset period for plan
	QuotaResetPeriod        string `json:"quota_reset_period" gorm:"type:varchar(16);default:'never'"`
	QuotaResetCustomSeconds int64  `json:"quota_reset_custom_seconds" gorm:"type:bigint;default:0"`

	CreatedAt int64 `json:"created_at" gorm:"bigint"`
	UpdatedAt int64 `json:"updated_at" gorm:"bigint"`
}

func (p *SubscriptionPlan) BeforeCreate(tx *gorm.DB) error {
	now := common.GetTimestamp()
	p.CreatedAt = now
	p.UpdatedAt = now
	return nil
}

func (p *SubscriptionPlan) BeforeUpdate(tx *gorm.DB) error {
	p.UpdatedAt = common.GetTimestamp()
	return nil
}

func (p *SubscriptionPlan) NormalizeDefaults() {
	if p.AllowBalancePay == nil {
		p.AllowBalancePay = common.GetPointer(true)
	}
}

// Subscription order (payment -> webhook -> create UserSubscription)
type SubscriptionOrder struct {
	Id                    int     `json:"id"`
	UserId                int     `json:"user_id" gorm:"index"`
	PlanId                int     `json:"plan_id" gorm:"index"`
	UserSubscriptionId    int     `json:"user_subscription_id" gorm:"type:int;default:0;index"`
	Money                 float64 `json:"money"`
	EpayChannelId         int     `json:"epay_channel_id" gorm:"index;index:idx_epay_subscription_daily,priority:1"`
	EpayChannelRevisionId int     `json:"epay_channel_revision_id" gorm:"index"`
	EpayChannelName       string  `json:"epay_channel_name" gorm:"type:varchar(128)"`
	EpayPayCNY            string  `json:"epay_pay_cny" gorm:"type:varchar(64)"`
	EpayPayCents          int64   `json:"-" gorm:"type:bigint;default:0"`
	EpayCheckoutFormJSON  string  `gorm:"-" json:"-"`
	EpayQuoteSnapshot     string  `json:"-" gorm:"type:text"`

	TradeNo          string `json:"trade_no" gorm:"unique;type:varchar(255);index"`
	PaymentMethod    string `json:"payment_method" gorm:"type:varchar(50);index:idx_epay_subscription_daily,priority:2"`
	PaymentProvider  string `json:"payment_provider" gorm:"type:varchar(50);default:'';index:idx_epay_sub_expiry,priority:1"`
	Status           string `json:"status" gorm:"index:idx_epay_sub_expiry,priority:2"`
	CreateTime       int64  `json:"create_time" gorm:"index:idx_epay_subscription_daily,priority:3;index:idx_epay_sub_expiry,priority:3"`
	CompleteTime     int64  `json:"complete_time"`
	RefundTime       int64  `json:"refund_time"`
	RefundOperatorId int    `json:"refund_operator_id" gorm:"type:int;default:0;index"`
	RefundReason     string `json:"refund_reason" gorm:"type:text"`

	ProviderPayload string `json:"provider_payload" gorm:"type:text"`
}

func (o *SubscriptionOrder) Insert() error {
	if o.CreateTime == 0 {
		o.CreateTime = common.GetTimestamp()
	}
	return DB.Create(o).Error
}

func (o *SubscriptionOrder) Update() error {
	return DB.Save(o).Error
}

func GetSubscriptionOrderByTradeNo(tradeNo string) *SubscriptionOrder {
	if tradeNo == "" {
		return nil
	}
	var order SubscriptionOrder
	if err := DB.Where("trade_no = ?", tradeNo).First(&order).Error; err != nil {
		return nil
	}
	return &order
}

// User subscription instance
type UserSubscription struct {
	Id           int `json:"id"`
	UserId       int `json:"user_id" gorm:"index;index:idx_user_sub_active,priority:1"`
	PlanId       int `json:"plan_id" gorm:"index"`
	RedemptionId int `json:"redemption_id" gorm:"type:int;default:0;index"`

	AmountTotal int64 `json:"amount_total" gorm:"type:bigint;not null;default:0"`
	AmountUsed  int64 `json:"amount_used" gorm:"type:bigint;not null;default:0"`

	StartTime int64  `json:"start_time" gorm:"bigint"`
	EndTime   int64  `json:"end_time" gorm:"bigint;index;index:idx_user_sub_active,priority:3"`
	Status    string `json:"status" gorm:"type:varchar(32);index;index:idx_user_sub_active,priority:2"` // active/expired/cancelled

	Source string `json:"source" gorm:"type:varchar(32);default:'order'"` // order/admin

	LastResetTime int64 `json:"last_reset_time" gorm:"type:bigint;default:0"`
	NextResetTime int64 `json:"next_reset_time" gorm:"type:bigint;default:0;index"`
	ResetCount    int   `json:"reset_count" gorm:"type:int;not null;default:0"`

	UpgradeGroup  string `json:"upgrade_group" gorm:"type:varchar(64);default:''"`
	PrevUserGroup string `json:"prev_user_group" gorm:"type:varchar(64);default:''"`

	CreatedAt int64 `json:"created_at" gorm:"bigint"`
	UpdatedAt int64 `json:"updated_at" gorm:"bigint"`
}

func (s *UserSubscription) BeforeCreate(tx *gorm.DB) error {
	now := common.GetTimestamp()
	s.CreatedAt = now
	s.UpdatedAt = now
	return nil
}

func (s *UserSubscription) BeforeUpdate(tx *gorm.DB) error {
	s.UpdatedAt = common.GetTimestamp()
	return nil
}

type SubscriptionSummary struct {
	Subscription           *UserSubscription `json:"subscription"`
	PlanTitle              string            `json:"plan_title"`
	ResetRedemptionEnabled bool              `json:"reset_redemption_enabled"`
}

type ActiveUserSubscriptionUser struct {
	Id          int    `json:"id"`
	Username    string `json:"username"`
	DisplayName string `json:"display_name"`
	Email       string `json:"email"`
	Group       string `json:"group"`
	Role        int    `json:"role"`
	Status      int    `json:"status"`
	CreatedAt   int64  `json:"created_at"`
}

type ActiveUserSubscriptionItem struct {
	User          ActiveUserSubscriptionUser `json:"user"`
	Subscriptions []ActiveUserSubscription   `json:"subscriptions"`
}

type ActiveUserSubscription struct {
	Subscription UserSubscription `json:"subscription"`
	Plan         SubscriptionPlan `json:"plan"`
}

type ActiveUserSubscriptionFilter struct {
	UserId         int
	Username       string
	Email          string
	CreatedStartAt int64
	CreatedEndAt   int64
}

type DailySubscriptionQuotaStat struct {
	UserId    int
	Total     int64
	Remain    int64
	Unlimited bool
}

// GetDailySubscriptionQuotaStatsByUserIDs returns active daily-reset subscription quota stats by user.
func GetDailySubscriptionQuotaStatsByUserIDs(userIDs []int) (map[int]DailySubscriptionQuotaStat, error) {
	result := make(map[int]DailySubscriptionQuotaStat)
	if len(userIDs) == 0 {
		return result, nil
	}

	now := GetDBTimestamp()
	type statRow struct {
		UserId         int   `gorm:"column:user_id"`
		Total          int64 `gorm:"column:daily_total"`
		Remain         int64 `gorm:"column:daily_remain"`
		UnlimitedCount int64 `gorm:"column:unlimited_count"`
	}
	rows := make([]statRow, 0)

	err := DB.Table("user_subscriptions AS us").
		Select(`us.user_id AS user_id,
COALESCE(SUM(CASE WHEN us.amount_total > 0 THEN us.amount_total ELSE 0 END), 0) AS daily_total,
COALESCE(SUM(CASE WHEN us.amount_total > 0 THEN CASE WHEN us.amount_total - us.amount_used > 0 THEN us.amount_total - us.amount_used ELSE 0 END ELSE 0 END), 0) AS daily_remain,
COALESCE(SUM(CASE WHEN us.amount_total <= 0 THEN 1 ELSE 0 END), 0) AS unlimited_count`).
		Joins("JOIN subscription_plans AS sp ON sp.id = us.plan_id").
		Where("us.user_id IN ? AND us.status = ? AND us.end_time > ? AND sp.quota_reset_period = ?", userIDs, "active", now, SubscriptionResetDaily).
		Group("us.user_id").
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}

	for _, row := range rows {
		total := row.Total
		remain := row.Remain
		if total < 0 {
			total = 0
		}
		if remain < 0 {
			remain = 0
		}
		if total > 0 && remain > total {
			remain = total
		}
		result[row.UserId] = DailySubscriptionQuotaStat{
			UserId:    row.UserId,
			Total:     total,
			Remain:    remain,
			Unlimited: row.UnlimitedCount > 0,
		}
	}
	return result, nil
}

func calcPlanEndTime(start time.Time, plan *SubscriptionPlan) (int64, error) {
	if plan == nil {
		return 0, errors.New("plan is nil")
	}
	if plan.DurationValue <= 0 && plan.DurationUnit != SubscriptionDurationCustom {
		return 0, errors.New("duration_value must be > 0")
	}
	switch plan.DurationUnit {
	case SubscriptionDurationYear:
		return start.AddDate(plan.DurationValue, 0, 0).Unix(), nil
	case SubscriptionDurationMonth:
		return start.AddDate(0, plan.DurationValue, 0).Unix(), nil
	case SubscriptionDurationWeek:
		return start.AddDate(0, 0, plan.DurationValue*7).Unix(), nil
	case SubscriptionDurationDay:
		return start.Add(time.Duration(plan.DurationValue) * 24 * time.Hour).Unix(), nil
	case SubscriptionDurationHour:
		return start.Add(time.Duration(plan.DurationValue) * time.Hour).Unix(), nil
	case SubscriptionDurationCustom:
		if plan.CustomSeconds <= 0 {
			return 0, errors.New("custom_seconds must be > 0")
		}
		return start.Add(time.Duration(plan.CustomSeconds) * time.Second).Unix(), nil
	default:
		return 0, fmt.Errorf("invalid duration_unit: %s", plan.DurationUnit)
	}
}

func NormalizeResetPeriod(period string) string {
	switch strings.TrimSpace(period) {
	case SubscriptionResetDaily, SubscriptionResetWeekly, SubscriptionResetMonthly, SubscriptionResetCustom:
		return strings.TrimSpace(period)
	default:
		return SubscriptionResetNever
	}
}

func calcNextResetTime(base time.Time, plan *SubscriptionPlan, endUnix int64) int64 {
	if plan == nil {
		return 0
	}
	period := NormalizeResetPeriod(plan.QuotaResetPeriod)
	if period == SubscriptionResetNever {
		return 0
	}
	var next time.Time
	switch period {
	case SubscriptionResetDaily:
		next = time.Date(base.Year(), base.Month(), base.Day(), 0, 0, 0, 0, base.Location()).
			AddDate(0, 0, 1)
	case SubscriptionResetWeekly:
		// Align to next Monday 00:00
		weekday := int(base.Weekday()) // Sunday=0
		// Convert to Monday=1..Sunday=7
		if weekday == 0 {
			weekday = 7
		}
		daysUntil := 8 - weekday
		next = time.Date(base.Year(), base.Month(), base.Day(), 0, 0, 0, 0, base.Location()).
			AddDate(0, 0, daysUntil)
	case SubscriptionResetMonthly:
		// Align to first day of next month 00:00
		next = time.Date(base.Year(), base.Month(), 1, 0, 0, 0, 0, base.Location()).
			AddDate(0, 1, 0)
	case SubscriptionResetCustom:
		if plan.QuotaResetCustomSeconds <= 0 {
			return 0
		}
		next = base.Add(time.Duration(plan.QuotaResetCustomSeconds) * time.Second)
	default:
		return 0
	}
	if endUnix > 0 && next.Unix() > endUnix {
		return 0
	}
	return next.Unix()
}

func GetSubscriptionPlanById(id int) (*SubscriptionPlan, error) {
	return getSubscriptionPlanByIdTx(nil, id)
}

func getSubscriptionPlanByIdTx(tx *gorm.DB, id int) (*SubscriptionPlan, error) {
	if id <= 0 {
		return nil, errors.New("invalid plan id")
	}
	key := subscriptionPlanCacheKey(id)
	if key != "" {
		if cached, found, err := getSubscriptionPlanCache().Get(key); err == nil && found {
			cached.NormalizeDefaults()
			return &cached, nil
		}
	}
	var plan SubscriptionPlan
	query := DB
	if tx != nil {
		query = tx
	}
	if err := query.Where("id = ?", id).First(&plan).Error; err != nil {
		return nil, err
	}
	plan.NormalizeDefaults()
	_ = getSubscriptionPlanCache().SetWithTTL(key, plan, subscriptionPlanCacheTTL())
	return &plan, nil
}

func CountUserSubscriptionsByPlan(userId int, planId int) (int64, error) {
	if userId <= 0 || planId <= 0 {
		return 0, errors.New("invalid userId or planId")
	}
	var count int64
	if err := DB.Model(&UserSubscription{}).
		Where("user_id = ? AND plan_id = ?", userId, planId).
		Count(&count).Error; err != nil {
		return 0, err
	}
	return count, nil
}

func NormalizeSubscriptionAllowedGroups(groups string) string {
	parts := strings.Split(groups, ",")
	seen := make(map[string]struct{}, len(parts))
	normalized := make([]string, 0, len(parts))
	for _, group := range parts {
		group = strings.TrimSpace(group)
		if group == "" {
			continue
		}
		if _, ok := seen[group]; ok {
			continue
		}
		seen[group] = struct{}{}
		normalized = append(normalized, group)
	}
	return strings.Join(normalized, ",")
}

func SubscriptionAllowedGroupSet(groups string) map[string]struct{} {
	groups = NormalizeSubscriptionAllowedGroups(groups)
	if groups == "" {
		return nil
	}
	parts := strings.Split(groups, ",")
	set := make(map[string]struct{}, len(parts))
	for _, group := range parts {
		group = strings.TrimSpace(group)
		if group != "" {
			set[group] = struct{}{}
		}
	}
	return set
}

func SubscriptionPlanSupportsAnyGroup(allowedGroups string, candidateGroups []string) bool {
	allowedSet := SubscriptionAllowedGroupSet(allowedGroups)
	if len(allowedSet) == 0 {
		return true
	}
	for _, group := range candidateGroups {
		group = strings.TrimSpace(group)
		if group == "" {
			continue
		}
		if _, ok := allowedSet[group]; ok {
			return true
		}
	}
	return false
}

func SubscriptionCandidateGroupDisplay(candidateGroups []string) string {
	for _, group := range candidateGroups {
		group = strings.TrimSpace(group)
		if group != "" {
			return group
		}
	}
	return "auto"
}

func GetActiveSubscriptionAllowedGroups(userId int) (string, error) {
	if userId <= 0 {
		return "", errors.New("invalid userId")
	}
	now := GetDBTimestamp()
	var subs []UserSubscription
	if err := DB.Where("user_id = ? AND status = ? AND end_time > ?", userId, "active", now).
		Find(&subs).Error; err != nil {
		return "", err
	}
	if len(subs) == 0 {
		return "", nil
	}
	hasUnlimitedPlan := false
	allowedSet := map[string]struct{}{}
	for _, sub := range subs {
		plan, err := getSubscriptionPlanByIdTx(nil, sub.PlanId)
		if err != nil {
			return "", err
		}
		planSet := SubscriptionAllowedGroupSet(plan.AllowedGroups)
		if len(planSet) == 0 {
			hasUnlimitedPlan = true
			break
		}
		for group := range planSet {
			allowedSet[group] = struct{}{}
		}
	}
	if hasUnlimitedPlan || len(allowedSet) == 0 {
		return "", nil
	}
	groups := make([]string, 0, len(allowedSet))
	for group := range allowedSet {
		groups = append(groups, group)
	}
	sort.Strings(groups)
	return strings.Join(groups, ","), nil
}

func getUserGroupByIdTx(tx *gorm.DB, userId int) (string, error) {
	if userId <= 0 {
		return "", errors.New("invalid userId")
	}
	if tx == nil {
		tx = DB
	}
	groupCol := commonGroupCol
	if groupCol == "" {
		groupCol = "`group`"
		if common.UsingPostgreSQL {
			groupCol = `"group"`
		}
	}
	var group string
	if err := tx.Model(&User{}).Where("id = ?", userId).Select(groupCol).Find(&group).Error; err != nil {
		return "", err
	}
	return group, nil
}

func downgradeUserGroupForSubscriptionTx(tx *gorm.DB, sub *UserSubscription, now int64) (string, error) {
	if tx == nil || sub == nil {
		return "", errors.New("invalid downgrade args")
	}
	upgradeGroup := strings.TrimSpace(sub.UpgradeGroup)
	if upgradeGroup == "" {
		return "", nil
	}
	currentGroup, err := getUserGroupByIdTx(tx, sub.UserId)
	if err != nil {
		return "", err
	}
	if currentGroup != upgradeGroup {
		return "", nil
	}
	var activeSub UserSubscription
	activeQuery := tx.Where("user_id = ? AND status = ? AND end_time > ? AND id <> ? AND upgrade_group <> ''",
		sub.UserId, "active", now, sub.Id).
		Order("end_time desc, id desc").
		Limit(1).
		Find(&activeSub)
	if activeQuery.Error == nil && activeQuery.RowsAffected > 0 {
		return "", nil
	}
	prevGroup := strings.TrimSpace(sub.PrevUserGroup)
	if prevGroup == "" || prevGroup == currentGroup {
		return "", nil
	}
	if err := updateUserGroupTx(tx, sub.UserId, prevGroup); err != nil {
		return "", err
	}
	return prevGroup, nil
}

func CreateUserSubscriptionFromPlanTx(tx *gorm.DB, userId int, plan *SubscriptionPlan, source string) (*UserSubscription, error) {
	if tx == nil {
		return nil, errors.New("tx is nil")
	}
	if plan == nil || plan.Id == 0 {
		return nil, errors.New("invalid plan")
	}
	if userId <= 0 {
		return nil, errors.New("invalid user id")
	}
	if plan.MaxPurchasePerUser > 0 {
		var count int64
		if err := tx.Model(&UserSubscription{}).
			Where("user_id = ? AND plan_id = ?", userId, plan.Id).
			Count(&count).Error; err != nil {
			return nil, err
		}
		if count >= int64(plan.MaxPurchasePerUser) {
			return nil, errors.New("已达到该套餐购买上限")
		}
	}
	nowUnix := getDBTimestampTx(tx)
	now := time.Unix(nowUnix, 0)
	endUnix, err := calcPlanEndTime(now, plan)
	if err != nil {
		return nil, err
	}
	resetBase := now
	nextReset := calcNextResetTime(resetBase, plan, endUnix)
	lastReset := int64(0)
	if nextReset > 0 {
		lastReset = now.Unix()
	}
	upgradeGroup := strings.TrimSpace(plan.UpgradeGroup)
	prevGroup := ""
	if upgradeGroup != "" {
		currentGroup, err := getUserGroupByIdTx(tx, userId)
		if err != nil {
			return nil, err
		}
		if currentGroup != upgradeGroup {
			prevGroup = currentGroup
			if err := updateUserGroupTx(tx, userId, upgradeGroup); err != nil {
				return nil, err
			}
		}
	}
	sub := &UserSubscription{
		UserId:        userId,
		PlanId:        plan.Id,
		AmountTotal:   plan.TotalAmount,
		AmountUsed:    0,
		StartTime:     now.Unix(),
		EndTime:       endUnix,
		Status:        "active",
		Source:        source,
		LastResetTime: lastReset,
		NextResetTime: nextReset,
		UpgradeGroup:  upgradeGroup,
		PrevUserGroup: prevGroup,
		CreatedAt:     common.GetTimestamp(),
		UpdatedAt:     common.GetTimestamp(),
	}
	if err := tx.Create(sub).Error; err != nil {
		return nil, err
	}
	if err := SyncUserSubscriptionDailyStatTx(tx, sub, plan, nowUnix); err != nil {
		return nil, err
	}
	return sub, nil
}

// CompleteSubscriptionOrder is idempotent and creates a UserSubscription snapshot from the plan.
// expectedPaymentProvider guards against cross-gateway callbacks. actualPaymentMethod records
// the provider-specific payment type when it differs from the originally selected method.
func CompleteSubscriptionOrder(tradeNo string, providerPayload string, expectedPaymentProvider string, actualPaymentMethod string) error {
	if tradeNo == "" {
		return errors.New("tradeNo is empty")
	}
	refCol := "`trade_no`"
	if common.UsingPostgreSQL {
		refCol = `"trade_no"`
	}
	var logUserId int
	var logPlanTitle string
	var logMoney float64
	var logPaymentMethod string
	var upgradeGroup string
	err := DB.Transaction(func(tx *gorm.DB) error {
		var order SubscriptionOrder
		if err := lockForUpdate(tx).Where(refCol+" = ?", tradeNo).First(&order).Error; err != nil {
			return ErrSubscriptionOrderNotFound
		}
		if expectedPaymentProvider != "" && order.PaymentProvider != expectedPaymentProvider {
			return ErrPaymentMethodMismatch
		}
		if order.Status == common.TopUpStatusSuccess {
			return nil
		}
		if order.Status != common.TopUpStatusPending || (order.PaymentProvider == PaymentProviderEpay && epayOrderExpired(order.CreateTime, common.GetTimestamp())) {
			return ErrSubscriptionOrderStatusInvalid
		}
		plan, err := getSubscriptionPlanByIdTx(tx, order.PlanId)
		if err != nil {
			return err
		}
		if !plan.Enabled {
			// still allow completion for already purchased orders
		}
		upgradeGroup = strings.TrimSpace(plan.UpgradeGroup)
		sub, err := CreateUserSubscriptionFromPlanTx(tx, order.UserId, plan, "order")
		if err != nil {
			return err
		}
		order.UserSubscriptionId = sub.Id
		if err := upsertSubscriptionTopUpTx(tx, &order); err != nil {
			return err
		}
		order.Status = common.TopUpStatusSuccess
		order.CompleteTime = common.GetTimestamp()
		if providerPayload != "" {
			order.ProviderPayload = providerPayload
		}
		if actualPaymentMethod != "" && order.PaymentMethod != actualPaymentMethod {
			order.PaymentMethod = actualPaymentMethod
		}
		if err := tx.Save(&order).Error; err != nil {
			return err
		}
		logUserId = order.UserId
		logPlanTitle = plan.Title
		logMoney = order.Money
		logPaymentMethod = order.PaymentMethod
		return nil
	})
	if err != nil {
		return err
	}
	if upgradeGroup != "" && logUserId > 0 {
		_ = UpdateUserGroupCache(logUserId, upgradeGroup)
	}
	if logUserId > 0 {
		msg := fmt.Sprintf("订阅购买成功，套餐: %s，支付金额: %.2f，支付方式: %s", logPlanTitle, logMoney, logPaymentMethod)
		RecordLog(logUserId, LogTypeTopup, msg)
	}
	return nil
}

func upsertSubscriptionTopUpTx(tx *gorm.DB, order *SubscriptionOrder) error {
	if tx == nil || order == nil {
		return errors.New("invalid subscription order")
	}
	now := common.GetTimestamp()
	var topup TopUp
	if err := tx.Where("trade_no = ?", order.TradeNo).First(&topup).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			topup = TopUp{
				UserId:        order.UserId,
				Amount:        0,
				Money:         order.Money,
				EpayChannelId: order.EpayChannelId, EpayChannelRevisionId: order.EpayChannelRevisionId,
				EpayChannelName: order.EpayChannelName, EpayPayCNY: order.EpayPayCNY, EpayQuoteSnapshot: order.EpayQuoteSnapshot,
				TradeNo:         order.TradeNo,
				PaymentMethod:   order.PaymentMethod,
				PaymentProvider: order.PaymentProvider,
				CreateTime:      order.CreateTime,
				CompleteTime:    now,
				Status:          common.TopUpStatusSuccess,
			}
			return tx.Create(&topup).Error
		}
		return err
	}
	topup.Money = order.Money
	topup.EpayChannelId = order.EpayChannelId
	topup.EpayChannelRevisionId = order.EpayChannelRevisionId
	topup.EpayChannelName = order.EpayChannelName
	topup.EpayPayCNY = order.EpayPayCNY
	topup.EpayQuoteSnapshot = order.EpayQuoteSnapshot
	if topup.PaymentMethod == "" {
		topup.PaymentMethod = order.PaymentMethod
	}
	if topup.PaymentProvider == "" {
		topup.PaymentProvider = order.PaymentProvider
	}
	if topup.CreateTime == 0 {
		topup.CreateTime = order.CreateTime
	}
	topup.CompleteTime = now
	topup.Status = common.TopUpStatusSuccess
	return tx.Save(&topup).Error
}

func ExpireSubscriptionOrder(tradeNo string, expectedPaymentProvider string) error {
	if tradeNo == "" {
		return errors.New("tradeNo is empty")
	}
	refCol := "`trade_no`"
	if common.UsingPostgreSQL {
		refCol = `"trade_no"`
	}
	return DB.Transaction(func(tx *gorm.DB) error {
		var order SubscriptionOrder
		if err := lockForUpdate(tx).Where(refCol+" = ?", tradeNo).First(&order).Error; err != nil {
			return ErrSubscriptionOrderNotFound
		}
		if expectedPaymentProvider != "" && order.PaymentProvider != expectedPaymentProvider {
			return ErrPaymentMethodMismatch
		}
		if order.Status != common.TopUpStatusPending {
			return nil
		}
		order.Status = common.TopUpStatusExpired
		order.CompleteTime = common.GetTimestamp()
		return tx.Save(&order).Error
	})
}

// Admin bind (no payment). Creates a UserSubscription from a plan.
func AdminBindSubscription(userId int, planId int, sourceNote string) (string, error) {
	if userId <= 0 || planId <= 0 {
		return "", errors.New("invalid userId or planId")
	}
	plan, err := GetSubscriptionPlanById(planId)
	if err != nil {
		return "", err
	}
	err = DB.Transaction(func(tx *gorm.DB) error {
		_, err := CreateUserSubscriptionFromPlanTx(tx, userId, plan, "admin")
		return err
	})
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(plan.UpgradeGroup) != "" {
		_ = UpdateUserGroupCache(userId, plan.UpgradeGroup)
		return fmt.Sprintf("用户分组将升级到 %s", plan.UpgradeGroup), nil
	}
	return "", nil
}

func calcSubscriptionBalanceQuota(priceAmount float64) (int, error) {
	if priceAmount <= 0 {
		return 0, nil
	}
	if common.QuotaPerUnit <= 0 {
		return 0, errors.New("额度单位配置错误")
	}
	quota := decimal.NewFromFloat(priceAmount).
		Mul(decimal.NewFromFloat(common.QuotaPerUnit)).
		Ceil().
		IntPart()
	return int(quota), nil
}

// PurchaseSubscriptionWithBalance creates a subscription by deducting the user's wallet quota.
func PurchaseSubscriptionWithBalance(userId int, planId int) error {
	if userId <= 0 || planId <= 0 {
		return errors.New("invalid userId or planId")
	}

	var logPlanTitle string
	var logMoney float64
	var chargedQuota int
	var upgradeGroup string
	err := DB.Transaction(func(tx *gorm.DB) error {
		plan, err := getSubscriptionPlanByIdTx(tx, planId)
		if err != nil {
			return err
		}
		if !plan.Enabled {
			return errors.New("套餐未启用")
		}
		if plan.PriceAmount < 0 {
			return errors.New("套餐价格不能为负数")
		}
		if plan.AllowBalancePay != nil && !*plan.AllowBalancePay {
			return errors.New("该套餐不允许使用余额兑换")
		}

		requiredQuota, err := calcSubscriptionBalanceQuota(plan.PriceAmount)
		if err != nil {
			return err
		}

		var user User
		if err := lockForUpdate(tx).Where("id = ?", userId).First(&user).Error; err != nil {
			return err
		}
		if requiredQuota > 0 && user.Quota < requiredQuota {
			return errors.New("余额不足")
		}
		if requiredQuota > 0 {
			if err := tx.Model(&User{}).Where("id = ?", userId).
				Update("quota", gorm.Expr("quota - ?", requiredQuota)).Error; err != nil {
				return err
			}
		}

		sub, err := CreateUserSubscriptionFromPlanTx(tx, userId, plan, PaymentMethodBalance)
		if err != nil {
			return err
		}

		now := common.GetTimestamp()
		tradeNo := fmt.Sprintf("SUBBALUSR%dNO%s%d", userId, common.GetRandomString(6), time.Now().UnixNano())
		order := &SubscriptionOrder{
			UserId:             userId,
			PlanId:             plan.Id,
			UserSubscriptionId: sub.Id,
			Money:              plan.PriceAmount,
			TradeNo:            tradeNo,
			PaymentMethod:      PaymentMethodBalance,
			PaymentProvider:    PaymentProviderBalance,
			Status:             common.TopUpStatusSuccess,
			CreateTime:         now,
			CompleteTime:       now,
			ProviderPayload:    fmt.Sprintf("charged_quota=%d", requiredQuota),
		}
		if err := tx.Create(order).Error; err != nil {
			return err
		}
		if err := upsertSubscriptionTopUpTx(tx, order); err != nil {
			return err
		}

		logPlanTitle = plan.Title
		logMoney = plan.PriceAmount
		chargedQuota = requiredQuota
		upgradeGroup = strings.TrimSpace(plan.UpgradeGroup)
		return nil
	})
	if err != nil {
		return err
	}

	if chargedQuota > 0 {
		if err := cacheDecrUserQuota(userId, int64(chargedQuota)); err != nil {
			common.SysLog("failed to decrease user quota cache after subscription balance purchase: " + err.Error())
		}
	}
	if upgradeGroup != "" {
		_ = UpdateUserGroupCache(userId, upgradeGroup)
	}
	msg := fmt.Sprintf("使用余额购买订阅成功，套餐: %s，支付金额: %.2f，扣除额度: %d", logPlanTitle, logMoney, chargedQuota)
	RecordLog(userId, LogTypeTopup, msg)
	return nil
}

// GetAllActiveUserSubscriptions returns all active subscriptions for a user.
func GetAllActiveUserSubscriptions(userId int) ([]SubscriptionSummary, error) {
	if userId <= 0 {
		return nil, errors.New("invalid userId")
	}
	now := common.GetTimestamp()
	var subs []UserSubscription
	err := DB.Where("user_id = ? AND status = ? AND end_time > ?", userId, "active", now).
		Order("end_time desc, id desc").
		Find(&subs).Error
	if err != nil {
		return nil, err
	}
	return buildSubscriptionSummaries(subs)
}

// HasActiveUserSubscription returns whether the user has any active subscription.
// This is a lightweight existence check to avoid heavy pre-consume transactions.
func HasActiveUserSubscription(userId int) (bool, error) {
	if userId <= 0 {
		return false, errors.New("invalid userId")
	}
	now := common.GetTimestamp()
	var count int64
	if err := DB.Model(&UserSubscription{}).
		Where("user_id = ? AND status = ? AND end_time > ?", userId, "active", now).
		Count(&count).Error; err != nil {
		return false, err
	}
	return count > 0, nil
}

// GetAllUserSubscriptions returns all subscriptions (active and expired) for a user.
func GetAllUserSubscriptions(userId int) ([]SubscriptionSummary, error) {
	if userId <= 0 {
		return nil, errors.New("invalid userId")
	}
	var subs []UserSubscription
	err := DB.Where("user_id = ?", userId).
		Order("end_time desc, id desc").
		Find(&subs).Error
	if err != nil {
		return nil, err
	}
	return buildSubscriptionSummaries(subs)
}

func applyActiveUserSubscriptionFilter(query *gorm.DB, filter ActiveUserSubscriptionFilter) *gorm.DB {
	query = query.Joins("JOIN users ON users.id = user_subscriptions.user_id")
	if filter.UserId > 0 {
		query = query.Where("users.id = ?", filter.UserId)
	}
	username := strings.TrimSpace(filter.Username)
	if username != "" {
		query = query.Where("users.username LIKE ?", "%"+username+"%")
	}
	email := strings.TrimSpace(filter.Email)
	if email != "" {
		query = query.Where("users.email LIKE ?", "%"+email+"%")
	}
	if filter.CreatedStartAt > 0 {
		query = query.Where("users.created_at >= ?", filter.CreatedStartAt)
	}
	if filter.CreatedEndAt > 0 {
		query = query.Where("users.created_at <= ?", filter.CreatedEndAt)
	}
	return query
}

func GetActiveUserSubscriptionsPage(pageInfo *common.PageInfo, filter ActiveUserSubscriptionFilter) ([]ActiveUserSubscriptionItem, int64, error) {
	if pageInfo == nil {
		pageInfo = &common.PageInfo{Page: 1, PageSize: common.ItemsPerPage}
	}
	now := GetDBTimestamp()

	base := DB.Model(&UserSubscription{}).
		Where("user_subscriptions.status = ? AND user_subscriptions.end_time > ?", "active", now)
	base = applyActiveUserSubscriptionFilter(base, filter)

	var total int64
	if err := base.Distinct("user_subscriptions.user_id").Count(&total).Error; err != nil {
		return nil, 0, err
	}
	if total == 0 {
		return []ActiveUserSubscriptionItem{}, 0, nil
	}

	type userIdRow struct {
		UserId int `gorm:"column:user_id"`
	}
	rows := make([]userIdRow, 0, pageInfo.GetPageSize())
	listQuery := DB.Model(&UserSubscription{}).
		Select("user_subscriptions.user_id").
		Where("user_subscriptions.status = ? AND user_subscriptions.end_time > ?", "active", now)
	listQuery = applyActiveUserSubscriptionFilter(listQuery, filter)
	if err := listQuery.
		Group("user_subscriptions.user_id").
		Order("user_subscriptions.user_id desc").
		Limit(pageInfo.GetPageSize()).
		Offset(pageInfo.GetStartIdx()).
		Scan(&rows).Error; err != nil {
		return nil, 0, err
	}
	if len(rows) == 0 {
		return []ActiveUserSubscriptionItem{}, total, nil
	}

	userIds := make([]int, 0, len(rows))
	for _, row := range rows {
		if row.UserId > 0 {
			userIds = append(userIds, row.UserId)
		}
	}

	users := make([]User, 0, len(userIds))
	if err := DB.Model(&User{}).
		Select("id, username, display_name, email, "+commonGroupCol+", role, status, created_at").
		Where("id IN ?", userIds).
		Find(&users).Error; err != nil {
		return nil, 0, err
	}
	userMap := make(map[int]ActiveUserSubscriptionUser, len(users))
	for _, user := range users {
		userMap[user.Id] = ActiveUserSubscriptionUser{
			Id:          user.Id,
			Username:    user.Username,
			DisplayName: user.DisplayName,
			Email:       user.Email,
			Group:       user.Group,
			Role:        user.Role,
			Status:      user.Status,
			CreatedAt:   user.CreatedAt,
		}
	}

	subs := make([]UserSubscription, 0)
	if err := DB.Where("user_id IN ? AND status = ? AND end_time > ?", userIds, "active", now).
		Order("user_id desc").
		Order("start_time desc").
		Order("id desc").
		Find(&subs).Error; err != nil {
		return nil, 0, err
	}

	planIds := make([]int, 0)
	planIdSet := make(map[int]struct{})
	for _, sub := range subs {
		if sub.PlanId <= 0 {
			continue
		}
		if _, ok := planIdSet[sub.PlanId]; ok {
			continue
		}
		planIdSet[sub.PlanId] = struct{}{}
		planIds = append(planIds, sub.PlanId)
	}
	plans := make([]SubscriptionPlan, 0, len(planIds))
	if len(planIds) > 0 {
		if err := DB.Where("id IN ?", planIds).Find(&plans).Error; err != nil {
			return nil, 0, err
		}
	}
	planMap := make(map[int]SubscriptionPlan, len(plans))
	for _, plan := range plans {
		planMap[plan.Id] = plan
	}

	subMap := make(map[int][]ActiveUserSubscription, len(userIds))
	for _, sub := range subs {
		subMap[sub.UserId] = append(subMap[sub.UserId], ActiveUserSubscription{
			Subscription: sub,
			Plan:         planMap[sub.PlanId],
		})
	}

	result := make([]ActiveUserSubscriptionItem, 0, len(userIds))
	for _, userId := range userIds {
		userInfo, ok := userMap[userId]
		if !ok {
			userInfo = ActiveUserSubscriptionUser{Id: userId}
		}
		result = append(result, ActiveUserSubscriptionItem{
			User:          userInfo,
			Subscriptions: subMap[userId],
		})
	}
	return result, total, nil
}

func GetActiveUserSubscriptionIds(filter ActiveUserSubscriptionFilter) ([]int, error) {
	now := GetDBTimestamp()
	type subscriptionIdRow struct {
		Id int `gorm:"column:id"`
	}
	rows := make([]subscriptionIdRow, 0)
	query := DB.Model(&UserSubscription{}).
		Select("user_subscriptions.id").
		Where("user_subscriptions.status = ? AND user_subscriptions.end_time > ?", "active", now)
	query = applyActiveUserSubscriptionFilter(query, filter)
	if err := query.
		Order("user_subscriptions.user_id desc").
		Order("user_subscriptions.start_time desc").
		Order("user_subscriptions.id desc").
		Scan(&rows).Error; err != nil {
		return nil, err
	}
	ids := make([]int, 0, len(rows))
	for _, row := range rows {
		if row.Id > 0 {
			ids = append(ids, row.Id)
		}
	}
	return ids, nil
}

func buildSubscriptionSummaries(subs []UserSubscription) ([]SubscriptionSummary, error) {
	if len(subs) == 0 {
		return []SubscriptionSummary{}, nil
	}
	planIds := make([]int, 0, len(subs))
	seenPlanIds := make(map[int]struct{}, len(subs))
	for _, sub := range subs {
		if _, ok := seenPlanIds[sub.PlanId]; ok {
			continue
		}
		seenPlanIds[sub.PlanId] = struct{}{}
		planIds = append(planIds, sub.PlanId)
	}
	var plans []SubscriptionPlan
	if err := DB.Select("id", "title", "quota_reset_period").Where("id IN ?", planIds).Find(&plans).Error; err != nil {
		return nil, err
	}
	dailyResetPlans := make(map[int]bool, len(plans))
	planTitles := make(map[int]string, len(plans))
	for _, plan := range plans {
		dailyResetPlans[plan.Id] = NormalizeResetPeriod(plan.QuotaResetPeriod) == SubscriptionResetDaily
		planTitles[plan.Id] = plan.Title
	}
	result := make([]SubscriptionSummary, 0, len(subs))
	for _, sub := range subs {
		subCopy := sub
		result = append(result, SubscriptionSummary{
			Subscription:           &subCopy,
			PlanTitle:              planTitles[sub.PlanId],
			ResetRedemptionEnabled: dailyResetPlans[sub.PlanId],
		})
	}
	return result, nil
}

func cancelUserSubscriptionTx(tx *gorm.DB, sub *UserSubscription, now int64) error {
	if tx == nil || sub == nil || sub.Id <= 0 {
		return errors.New("invalid user subscription")
	}
	endTime := now
	if sub.EndTime > 0 && sub.EndTime < now {
		endTime = sub.EndTime
	}
	if err := tx.Model(&UserSubscription{}).Where("id = ?", sub.Id).Updates(map[string]interface{}{
		"status":     "cancelled",
		"end_time":   endTime,
		"updated_at": now,
	}).Error; err != nil {
		return err
	}
	sub.Status = "cancelled"
	sub.EndTime = endTime
	sub.UpdatedAt = now
	plan, err := getSubscriptionPlanByIdTx(tx, sub.PlanId)
	if err != nil {
		return err
	}
	return SyncUserSubscriptionDailyStatTx(tx, sub, plan, now)
}

func resolveSubscriptionOrderEntitlementTx(tx *gorm.DB, order *SubscriptionOrder) (*UserSubscription, error) {
	if tx == nil || order == nil || order.Id <= 0 {
		return nil, errors.New("invalid subscription order")
	}
	if order.UserSubscriptionId > 0 {
		var sub UserSubscription
		if err := lockForUpdate(tx).Where("id = ?", order.UserSubscriptionId).First(&sub).Error; err != nil {
			return nil, err
		}
		if sub.UserId != order.UserId || sub.PlanId != order.PlanId {
			return nil, errors.New("订阅订单关联的用户权益不匹配")
		}
		return &sub, nil
	}

	source := "order"
	if order.PaymentMethod == PaymentMethodBalance || order.PaymentProvider == PaymentProviderBalance {
		source = PaymentMethodBalance
	}
	var candidates []UserSubscription
	if err := tx.Where("user_id = ? AND plan_id = ? AND source = ?", order.UserId, order.PlanId, source).
		Order("id asc").Find(&candidates).Error; err != nil {
		return nil, err
	}
	if len(candidates) == 0 {
		return nil, errors.New("未找到订阅订单对应的用户权益")
	}

	candidateIds := make([]int, 0, len(candidates))
	for _, candidate := range candidates {
		candidateIds = append(candidateIds, candidate.Id)
	}
	var linkedOrders []SubscriptionOrder
	if err := tx.Select("user_subscription_id").
		Where("id <> ? AND user_subscription_id IN ?", order.Id, candidateIds).
		Find(&linkedOrders).Error; err != nil {
		return nil, err
	}
	linkedIds := make(map[int]struct{}, len(linkedOrders))
	for _, linkedOrder := range linkedOrders {
		linkedIds[linkedOrder.UserSubscriptionId] = struct{}{}
	}

	targetTime := order.CompleteTime
	if targetTime <= 0 {
		targetTime = order.CreateTime
	}
	var selected *UserSubscription
	var selectedDistance int64
	for i := range candidates {
		candidate := &candidates[i]
		if _, linked := linkedIds[candidate.Id]; linked {
			continue
		}
		distance := candidate.CreatedAt - targetTime
		if distance < 0 {
			distance = -distance
		}
		if selected == nil || distance < selectedDistance || (distance == selectedDistance && candidate.Id > selected.Id) {
			selected = candidate
			selectedDistance = distance
		}
	}
	if selected == nil {
		return nil, errors.New("订阅订单对应的用户权益已关联到其他订单")
	}
	if err := lockForUpdate(tx).Where("id = ?", selected.Id).First(selected).Error; err != nil {
		return nil, err
	}
	if err := tx.Model(&SubscriptionOrder{}).Where("id = ?", order.Id).
		Update("user_subscription_id", selected.Id).Error; err != nil {
		return nil, err
	}
	order.UserSubscriptionId = selected.Id
	return selected, nil
}

// AdminInvalidateUserSubscription marks a user subscription as cancelled and ends it immediately.
func AdminInvalidateUserSubscription(userSubscriptionId int) (string, error) {
	if userSubscriptionId <= 0 {
		return "", errors.New("invalid userSubscriptionId")
	}
	now := common.GetTimestamp()
	cacheGroup := ""
	downgradeGroup := ""
	var userId int
	err := DB.Transaction(func(tx *gorm.DB) error {
		var sub UserSubscription
		if err := lockForUpdate(tx).
			Where("id = ?", userSubscriptionId).First(&sub).Error; err != nil {
			return err
		}
		userId = sub.UserId
		if err := cancelUserSubscriptionTx(tx, &sub, now); err != nil {
			return err
		}
		target, err := downgradeUserGroupForSubscriptionTx(tx, &sub, now)
		if err != nil {
			return err
		}
		if target != "" {
			cacheGroup = target
			downgradeGroup = target
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	if cacheGroup != "" && userId > 0 {
		_ = UpdateUserGroupCache(userId, cacheGroup)
	}
	if downgradeGroup != "" {
		return fmt.Sprintf("用户分组将回退到 %s", downgradeGroup), nil
	}
	return "", nil
}

func resetUserSubscriptionUsedTx(tx *gorm.DB, userSubscriptionId int) (*UserSubscription, *SubscriptionPlan, error) {
	if tx == nil {
		return nil, nil, errors.New("tx is nil")
	}
	if userSubscriptionId <= 0 {
		return nil, nil, errors.New("invalid userSubscriptionId")
	}
	var sub UserSubscription
	if err := lockForUpdate(tx).
		Where("id = ?", userSubscriptionId).First(&sub).Error; err != nil {
		return nil, nil, err
	}
	plan, err := getSubscriptionPlanByIdTx(tx, sub.PlanId)
	if err != nil {
		return nil, nil, err
	}
	return resetLockedUserSubscriptionUsedTx(tx, &sub, plan)
}

func resetUserSubscriptionUsedByRedemptionTx(tx *gorm.DB, userSubscriptionId int, userId int) (*UserSubscription, *SubscriptionPlan, error) {
	if tx == nil {
		return nil, nil, errors.New("tx is nil")
	}
	if userSubscriptionId <= 0 || userId <= 0 {
		return nil, nil, ErrRedemptionSubscriptionUnavailable
	}
	now := getDBTimestampTx(tx)
	var sub UserSubscription
	if err := lockForUpdate(tx).
		Where("id = ? AND user_id = ? AND status = ? AND end_time > ?", userSubscriptionId, userId, "active", now).
		First(&sub).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil, ErrRedemptionSubscriptionUnavailable
		}
		return nil, nil, err
	}
	var plan SubscriptionPlan
	if err := tx.Where("id = ?", sub.PlanId).First(&plan).Error; err != nil {
		return nil, nil, err
	}
	plan.NormalizeDefaults()
	if NormalizeResetPeriod(plan.QuotaResetPeriod) != SubscriptionResetDaily {
		return nil, nil, ErrRedemptionResetUnsupported
	}
	return resetLockedUserSubscriptionUsedTx(tx, &sub, &plan)
}

func resetLockedUserSubscriptionUsedTx(tx *gorm.DB, sub *UserSubscription, plan *SubscriptionPlan) (*UserSubscription, *SubscriptionPlan, error) {
	if tx == nil || sub == nil || plan == nil {
		return nil, nil, errors.New("invalid reset args")
	}
	now := getDBTimestampTx(tx)
	sub.AmountUsed = 0
	sub.ResetCount++
	sub.UpdatedAt = common.GetTimestamp()
	if err := tx.Model(sub).Updates(map[string]interface{}{
		"amount_used": sub.AmountUsed,
		"reset_count": sub.ResetCount,
		"updated_at":  sub.UpdatedAt,
	}).Error; err != nil {
		return nil, nil, err
	}
	if err := SyncUserSubscriptionDailyStatTx(tx, sub, plan, now); err != nil {
		return nil, nil, err
	}
	return sub, plan, nil
}

// ResetUserSubscriptionUsed actively clears the used amount while preserving the purchased total amount snapshot.
func ResetUserSubscriptionUsed(userSubscriptionId int) (*UserSubscription, *SubscriptionPlan, error) {
	var updatedSub *UserSubscription
	var plan *SubscriptionPlan
	err := DB.Transaction(func(tx *gorm.DB) error {
		var err error
		updatedSub, plan, err = resetUserSubscriptionUsedTx(tx, userSubscriptionId)
		return err
	})
	if err != nil {
		return nil, nil, err
	}
	return updatedSub, plan, nil
}

// AdminResetUserSubscriptionUsed clears the used amount for admin-triggered resets.
func AdminResetUserSubscriptionUsed(userSubscriptionId int) (*UserSubscription, *SubscriptionPlan, error) {
	return ResetUserSubscriptionUsed(userSubscriptionId)
}

func AdminResetActiveUserSubscriptionsUsed(filter ActiveUserSubscriptionFilter) (int, error) {
	ids, err := GetActiveUserSubscriptionIds(filter)
	if err != nil {
		return 0, err
	}
	for idx, id := range ids {
		if _, _, err := ResetUserSubscriptionUsed(id); err != nil {
			return idx, err
		}
	}
	return len(ids), nil
}

// AdminDeleteUserSubscription hard-deletes a user subscription.
func AdminDeleteUserSubscription(userSubscriptionId int) (string, error) {
	if userSubscriptionId <= 0 {
		return "", errors.New("invalid userSubscriptionId")
	}
	now := common.GetTimestamp()
	cacheGroup := ""
	downgradeGroup := ""
	var userId int
	err := DB.Transaction(func(tx *gorm.DB) error {
		var sub UserSubscription
		if err := lockForUpdate(tx).
			Where("id = ?", userSubscriptionId).First(&sub).Error; err != nil {
			return err
		}
		userId = sub.UserId
		target, err := downgradeUserGroupForSubscriptionTx(tx, &sub, now)
		if err != nil {
			return err
		}
		if target != "" {
			cacheGroup = target
			downgradeGroup = target
		}
		if err := tx.Where("id = ?", userSubscriptionId).Delete(&UserSubscription{}).Error; err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	if cacheGroup != "" && userId > 0 {
		_ = UpdateUserGroupCache(userId, cacheGroup)
	}
	if downgradeGroup != "" {
		return fmt.Sprintf("用户分组将回退到 %s", downgradeGroup), nil
	}
	return "", nil
}

type SubscriptionPreConsumeResult struct {
	UserSubscriptionId int
	PreConsumed        int64
	AmountTotal        int64
	AmountUsedBefore   int64
	AmountUsedAfter    int64
}

// ExpireDueSubscriptions marks expired subscriptions and handles group downgrade.
func ExpireDueSubscriptions(limit int) (int, error) {
	if limit <= 0 {
		limit = 200
	}
	now := GetDBTimestamp()
	var subs []UserSubscription
	if err := DB.Where("status = ? AND end_time > 0 AND end_time <= ?", "active", now).
		Order("end_time asc, id asc").
		Limit(limit).
		Find(&subs).Error; err != nil {
		return 0, err
	}
	if len(subs) == 0 {
		return 0, nil
	}
	expiredCount := 0
	userIds := make(map[int]struct{}, len(subs))
	for _, sub := range subs {
		if sub.UserId > 0 {
			userIds[sub.UserId] = struct{}{}
		}
	}
	for userId := range userIds {
		cacheGroup := ""
		err := DB.Transaction(func(tx *gorm.DB) error {
			res := tx.Model(&UserSubscription{}).
				Where("user_id = ? AND status = ? AND end_time > 0 AND end_time <= ?", userId, "active", now).
				Updates(map[string]interface{}{
					"status":     "expired",
					"updated_at": common.GetTimestamp(),
				})
			if res.Error != nil {
				return res.Error
			}
			expiredCount += int(res.RowsAffected)

			// If there's an active upgraded subscription, keep current group.
			var activeSub UserSubscription
			activeQuery := tx.Where("user_id = ? AND status = ? AND end_time > ? AND upgrade_group <> ''",
				userId, "active", now).
				Order("end_time desc, id desc").
				Limit(1).
				Find(&activeSub)
			if activeQuery.Error == nil && activeQuery.RowsAffected > 0 {
				return nil
			}

			// No active upgraded subscription, downgrade to previous group if needed.
			var lastExpired UserSubscription
			expiredQuery := tx.Where("user_id = ? AND status = ? AND upgrade_group <> ''",
				userId, "expired").
				Order("end_time desc, id desc").
				Limit(1).
				Find(&lastExpired)
			if expiredQuery.Error != nil || expiredQuery.RowsAffected == 0 {
				return nil
			}
			upgradeGroup := strings.TrimSpace(lastExpired.UpgradeGroup)
			prevGroup := strings.TrimSpace(lastExpired.PrevUserGroup)
			if upgradeGroup == "" || prevGroup == "" {
				return nil
			}
			currentGroup, err := getUserGroupByIdTx(tx, userId)
			if err != nil {
				return err
			}
			if currentGroup != upgradeGroup || currentGroup == prevGroup {
				return nil
			}
			if err := updateUserGroupTx(tx, userId, prevGroup); err != nil {
				return err
			}
			cacheGroup = prevGroup
			return nil
		})
		if err != nil {
			return expiredCount, err
		}
		if cacheGroup != "" {
			_ = UpdateUserGroupCache(userId, cacheGroup)
		}
	}
	for _, sub := range subs {
		subCopy := sub
		subCopy.Status = "expired"
		if subCopy.EndTime <= 0 {
			subCopy.EndTime = now
		}
		if err := DB.Transaction(func(tx *gorm.DB) error {
			plan, err := getSubscriptionPlanByIdTx(tx, subCopy.PlanId)
			if err != nil {
				return err
			}
			return SyncUserSubscriptionDailyStatTx(tx, &subCopy, plan, now)
		}); err != nil {
			return expiredCount, err
		}
	}
	return expiredCount, nil
}

// SubscriptionPreConsumeRecord stores idempotent pre-consume operations per request.
type SubscriptionPreConsumeRecord struct {
	Id                 int    `json:"id"`
	RequestId          string `json:"request_id" gorm:"type:varchar(64);uniqueIndex"`
	UserId             int    `json:"user_id" gorm:"index"`
	UserSubscriptionId int    `json:"user_subscription_id" gorm:"index"`
	PreConsumed        int64  `json:"pre_consumed" gorm:"type:bigint;not null;default:0"`
	Status             string `json:"status" gorm:"type:varchar(32);index"` // consumed/refunded
	CreatedAt          int64  `json:"created_at" gorm:"bigint"`
	UpdatedAt          int64  `json:"updated_at" gorm:"bigint;index"`
}

func (r *SubscriptionPreConsumeRecord) BeforeCreate(tx *gorm.DB) error {
	now := common.GetTimestamp()
	r.CreatedAt = now
	r.UpdatedAt = now
	return nil
}

func (r *SubscriptionPreConsumeRecord) BeforeUpdate(tx *gorm.DB) error {
	r.UpdatedAt = common.GetTimestamp()
	return nil
}

func maybeResetUserSubscriptionWithPlanTx(tx *gorm.DB, sub *UserSubscription, plan *SubscriptionPlan, now int64) error {
	if tx == nil || sub == nil || plan == nil {
		return errors.New("invalid reset args")
	}
	if sub.NextResetTime > 0 && sub.NextResetTime > now {
		return nil
	}
	if NormalizeResetPeriod(plan.QuotaResetPeriod) == SubscriptionResetNever {
		return nil
	}
	baseUnix := sub.LastResetTime
	if baseUnix <= 0 {
		baseUnix = sub.StartTime
	}
	base := time.Unix(baseUnix, 0)
	next := calcNextResetTime(base, plan, sub.EndTime)
	advanced := false
	for next > 0 && next <= now {
		advanced = true
		base = time.Unix(next, 0)
		next = calcNextResetTime(base, plan, sub.EndTime)
	}
	if !advanced {
		if sub.NextResetTime == 0 && next > 0 {
			sub.NextResetTime = next
			sub.LastResetTime = base.Unix()
			if err := tx.Save(sub).Error; err != nil {
				return err
			}
			return SyncUserSubscriptionDailyStatTx(tx, sub, plan, now)
		}
		return nil
	}
	sub.AmountUsed = 0
	sub.LastResetTime = base.Unix()
	sub.NextResetTime = next
	if err := tx.Save(sub).Error; err != nil {
		return err
	}
	return SyncUserSubscriptionDailyStatTx(tx, sub, plan, now)
}

// PreConsumeUserSubscription pre-consumes from any active subscription total quota.
func PreConsumeUserSubscription(requestId string, userId int, modelName string, quotaType int, amount int64, candidateGroups []string) (*SubscriptionPreConsumeResult, error) {
	if userId <= 0 {
		return nil, errors.New("invalid userId")
	}
	if strings.TrimSpace(requestId) == "" {
		return nil, errors.New("requestId is empty")
	}
	if amount < 0 {
		return nil, errors.New("pre-consume amount cannot be negative")
	}
	now := GetDBTimestamp()

	returnValue := &SubscriptionPreConsumeResult{}

	err := DB.Transaction(func(tx *gorm.DB) error {
		var existing SubscriptionPreConsumeRecord
		query := tx.Where("request_id = ?", requestId).Limit(1).Find(&existing)
		if query.Error != nil {
			return query.Error
		}
		if query.RowsAffected > 0 {
			if existing.Status == "refunded" {
				return errors.New("subscription pre-consume already refunded")
			}
			var sub UserSubscription
			if err := tx.Where("id = ?", existing.UserSubscriptionId).First(&sub).Error; err != nil {
				return err
			}
			returnValue.UserSubscriptionId = sub.Id
			returnValue.PreConsumed = existing.PreConsumed
			returnValue.AmountTotal = sub.AmountTotal
			returnValue.AmountUsedBefore = sub.AmountUsed
			returnValue.AmountUsedAfter = sub.AmountUsed
			return nil
		}

		var subs []UserSubscription
		if err := lockForUpdate(tx).
			Where("user_id = ? AND status = ? AND end_time > ?", userId, "active", now).
			Order("end_time asc, id asc").
			Find(&subs).Error; err != nil {
			return errors.New("no active subscription")
		}
		if len(subs) == 0 {
			return errors.New("no active subscription")
		}
		unsupportedGroup := false
		hasSupportedGroup := false
		for _, candidate := range subs {
			sub := candidate
			plan, err := getSubscriptionPlanByIdTx(tx, sub.PlanId)
			if err != nil {
				return err
			}
			if err := maybeResetUserSubscriptionWithPlanTx(tx, &sub, plan, now); err != nil {
				return err
			}
			if !SubscriptionPlanSupportsAnyGroup(plan.AllowedGroups, candidateGroups) {
				unsupportedGroup = true
				continue
			}
			hasSupportedGroup = true
			usedBefore := sub.AmountUsed
			if sub.AmountTotal > 0 {
				remain := sub.AmountTotal - usedBefore
				if remain <= 0 || remain < amount {
					continue
				}
			}
			if amount == 0 {
				// Select an eligible plan for postpaid settlement without reserving quota.
				*returnValue = SubscriptionPreConsumeResult{
					UserSubscriptionId: sub.Id, AmountTotal: sub.AmountTotal,
					AmountUsedBefore: usedBefore, AmountUsedAfter: usedBefore,
				}
				return nil
			}
			record := &SubscriptionPreConsumeRecord{
				RequestId:          requestId,
				UserId:             userId,
				UserSubscriptionId: sub.Id,
				PreConsumed:        amount,
				Status:             "consumed",
			}
			if err := tx.Create(record).Error; err != nil {
				var dup SubscriptionPreConsumeRecord
				if err2 := tx.Where("request_id = ?", requestId).First(&dup).Error; err2 == nil {
					if dup.Status == "refunded" {
						return errors.New("subscription pre-consume already refunded")
					}
					returnValue.UserSubscriptionId = sub.Id
					returnValue.PreConsumed = dup.PreConsumed
					returnValue.AmountTotal = sub.AmountTotal
					returnValue.AmountUsedBefore = sub.AmountUsed
					returnValue.AmountUsedAfter = sub.AmountUsed
					return nil
				}
				return err
			}
			sub.AmountUsed += amount
			if err := tx.Save(&sub).Error; err != nil {
				return err
			}
			if err := SyncUserSubscriptionDailyStatTx(tx, &sub, plan, now); err != nil {
				return err
			}
			returnValue.UserSubscriptionId = sub.Id
			returnValue.PreConsumed = amount
			returnValue.AmountTotal = sub.AmountTotal
			returnValue.AmountUsedBefore = usedBefore
			returnValue.AmountUsedAfter = sub.AmountUsed
			return nil
		}
		if unsupportedGroup && !hasSupportedGroup {
			return fmt.Errorf("套餐不支持在 %s 下使用", SubscriptionCandidateGroupDisplay(candidateGroups))
		}
		return fmt.Errorf("subscription quota insufficient, need=%d", amount)
	})
	if err != nil {
		return nil, err
	}
	return returnValue, nil
}

// RefundSubscriptionPreConsume is idempotent and refunds pre-consumed subscription quota by requestId.
func RefundSubscriptionPreConsume(requestId string) error {
	if strings.TrimSpace(requestId) == "" {
		return errors.New("requestId is empty")
	}
	return DB.Transaction(func(tx *gorm.DB) error {
		var record SubscriptionPreConsumeRecord
		if err := lockForUpdate(tx).
			Where("request_id = ?", requestId).First(&record).Error; err != nil {
			return err
		}
		if record.Status == "refunded" {
			return nil
		}
		if record.PreConsumed <= 0 {
			record.Status = "refunded"
			return tx.Save(&record).Error
		}
		if err := postConsumeUserSubscriptionDeltaTx(tx, record.UserSubscriptionId, -record.PreConsumed); err != nil {
			return err
		}
		record.Status = "refunded"
		return tx.Save(&record).Error
	})
}

// ResetDueSubscriptions resets subscriptions whose next_reset_time has passed.
func ResetDueSubscriptions(limit int) (int, error) {
	if limit <= 0 {
		limit = 200
	}
	now := GetDBTimestamp()
	var subs []UserSubscription
	if err := DB.Where("next_reset_time > 0 AND next_reset_time <= ? AND status = ?", now, "active").
		Order("next_reset_time asc").
		Limit(limit).
		Find(&subs).Error; err != nil {
		return 0, err
	}
	if len(subs) == 0 {
		return 0, nil
	}
	resetCount := 0
	for _, sub := range subs {
		subCopy := sub
		plan, err := getSubscriptionPlanByIdTx(nil, sub.PlanId)
		if err != nil || plan == nil {
			continue
		}
		err = DB.Transaction(func(tx *gorm.DB) error {
			var locked UserSubscription
			if err := lockForUpdate(tx).
				Where("id = ? AND next_reset_time > 0 AND next_reset_time <= ?", subCopy.Id, now).
				First(&locked).Error; err != nil {
				return nil
			}
			if err := maybeResetUserSubscriptionWithPlanTx(tx, &locked, plan, now); err != nil {
				return err
			}
			resetCount++
			return nil
		})
		if err != nil {
			return resetCount, err
		}
	}
	return resetCount, nil
}

// CleanupSubscriptionPreConsumeRecords removes old idempotency records to keep table small.
func CleanupSubscriptionPreConsumeRecords(olderThanSeconds int64) (int64, error) {
	if olderThanSeconds <= 0 {
		olderThanSeconds = 7 * 24 * 3600
	}
	cutoff := GetDBTimestamp() - olderThanSeconds
	res := DB.Where("updated_at < ?", cutoff).Delete(&SubscriptionPreConsumeRecord{})
	return res.RowsAffected, res.Error
}

type SubscriptionPlanInfo struct {
	PlanId        int
	PlanTitle     string
	AllowedGroups string
}

func GetSubscriptionPlanInfoByUserSubscriptionId(userSubscriptionId int) (*SubscriptionPlanInfo, error) {
	if userSubscriptionId <= 0 {
		return nil, errors.New("invalid userSubscriptionId")
	}
	cacheKey := fmt.Sprintf("sub:%d", userSubscriptionId)
	if cached, found, err := getSubscriptionPlanInfoCache().Get(cacheKey); err == nil && found {
		return &cached, nil
	}
	var sub UserSubscription
	if err := DB.Where("id = ?", userSubscriptionId).First(&sub).Error; err != nil {
		return nil, err
	}
	plan, err := getSubscriptionPlanByIdTx(nil, sub.PlanId)
	if err != nil {
		return nil, err
	}
	info := &SubscriptionPlanInfo{
		PlanId:        sub.PlanId,
		PlanTitle:     plan.Title,
		AllowedGroups: plan.AllowedGroups,
	}
	_ = getSubscriptionPlanInfoCache().SetWithTTL(cacheKey, *info, subscriptionPlanInfoCacheTTL())
	return info, nil
}

// Update subscription used amount by delta (positive consume more, negative refund).
func PostConsumeUserSubscriptionDelta(userSubscriptionId int, delta int64) error {
	if userSubscriptionId <= 0 {
		return errors.New("invalid userSubscriptionId")
	}
	if delta == 0 {
		return nil
	}
	return DB.Transaction(func(tx *gorm.DB) error {
		return postConsumeUserSubscriptionDeltaTx(tx, userSubscriptionId, delta)
	})
}

// Reuse the caller's transaction for both balance updates and daily statistics.
// Opening another connection here deadlocks SQLite's single-connection pool and
// would split a subscription refund from its idempotency record.
func postConsumeUserSubscriptionDeltaTx(tx *gorm.DB, userSubscriptionId int, delta int64) error {
	var sub UserSubscription
	if err := lockForUpdate(tx).
		Where("id = ?", userSubscriptionId).
		First(&sub).Error; err != nil {
		return err
	}
	newUsed := sub.AmountUsed + delta
	if newUsed < 0 {
		newUsed = 0
	}
	if sub.AmountTotal > 0 && newUsed > sub.AmountTotal {
		return fmt.Errorf("subscription used exceeds total, used=%d total=%d", newUsed, sub.AmountTotal)
	}
	sub.AmountUsed = newUsed
	if err := tx.Save(&sub).Error; err != nil {
		return err
	}
	plan, err := getSubscriptionPlanByIdTx(tx, sub.PlanId)
	if err != nil {
		return err
	}
	return SyncUserSubscriptionDailyStatTx(tx, &sub, plan, getDBTimestampTx(tx))
}
