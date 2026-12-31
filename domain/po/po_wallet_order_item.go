package po

// WalletOrderItem 对应wallet_order_item表；资金记录不软删除。
type WalletOrderItem struct {
	// 订单项ID，雪花ID
	ItemID uint64 `json:"item_id,string" gorm:"column:item_id;type:bigint unsigned;primaryKey;index:idx_order_items,priority:2;not null;default:0"`
	// 所属订单ID
	OrderID uint64 `json:"order_id,string" gorm:"column:order_id;type:bigint unsigned;index:idx_order_items,priority:1;not null;default:0"`
	// 商品SPU ID快照
	SPUID uint64 `json:"spu_id,string" gorm:"column:spu_id;type:bigint unsigned;not null;default:0"`
	// 商品SPU名称快照
	SPUName string `json:"spu_name" gorm:"column:spu_name;type:varchar(200);not null;default:"`
	// 商品SPU图片快照
	SPUImage string `json:"spu_image" gorm:"column:spu_image;type:varchar(512);not null;default:"`
	// 商品分类ID快照
	CategoryID uint64 `json:"category_id,string" gorm:"column:category_id;type:bigint unsigned;not null;default:0"`
	// 商品SKU ID快照
	SKUID uint64 `json:"sku_id,string" gorm:"column:sku_id;type:bigint unsigned;not null;default:0"`
	// 商品SKU名称快照
	SKUName string `json:"sku_name" gorm:"column:sku_name;type:varchar(200);not null;default:"`
	// 商品SKU图片快照
	SKUImage string `json:"sku_image" gorm:"column:sku_image;type:varchar(512);not null;default:"`
	// 商品单价，分，币种取自订单
	UnitPrice uint64 `json:"unit_price" gorm:"column:unit_price;type:bigint unsigned;not null;default:0"`
	// 购买数量，必须为正
	Quantity uint32 `json:"quantity" gorm:"column:quantity;type:int unsigned;not null;default:0"`
	// 商品规格快照；NULL:无规格
	SKUAttrs *string `json:"sku_attrs" gorm:"column:sku_attrs;type:json;default:NULL"`
	// 活动优惠分摊金额，分
	PromotionAmount uint64 `json:"promotion_amount" gorm:"column:promotion_amount;type:bigint unsigned;not null;default:0"`
	// 优惠券分摊金额，分
	CouponAmount uint64 `json:"coupon_amount" gorm:"column:coupon_amount;type:bigint unsigned;not null;default:0"`
	// 积分抵扣分摊金额，分
	PointsAmount uint64 `json:"points_amount" gorm:"column:points_amount;type:bigint unsigned;not null;default:0"`
	// 本项应付金额，分，单价乘数量减去优惠
	PayableAmount uint64 `json:"payable_amount" gorm:"column:payable_amount;type:bigint unsigned;not null;default:0"`
	// 本项赠送积分
	GiftPoints uint64 `json:"gift_points" gorm:"column:gift_points;type:bigint unsigned;not null;default:0"`
	// 本项赠送成长值
	GiftGrowth uint64 `json:"gift_growth" gorm:"column:gift_growth;type:bigint unsigned;not null;default:0"`
	// 创建时间，毫秒
	CreatedTs uint64 `json:"created_ts" gorm:"column:created_ts;type:bigint unsigned;not null;default:0"`
}

func (WalletOrderItem) TableName() string { return "wallet_order_item" }
