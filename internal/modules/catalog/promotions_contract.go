package catalog

import "chustapp/internal/modules/catalog/promotions"

// Aksiyalar shartnomasi — boshqa modullar (kassa) catalog/promotions ichki
// paketiga emas, modul ildizi orqali murojaat qiladi (R8, ONDEXECOSY-690).
type (
	Promotion           = promotions.Promotion
	PromotionRepository = promotions.Repository
	PromotionRules      = promotions.Rules
	PromotionTarget     = promotions.Target
	PromotionCondition  = promotions.Condition
	PromotionPriceRule  = promotions.PriceRule
	PromotionPeriod     = promotions.Period
)

// Poster aksiyasi natijalari, sovg'a narxi turlari, ko'rsatish turi va birligi.
const (
	PromoResultGift    = promotions.ResultGift
	PromoResultAmount  = promotions.ResultAmount
	PromoResultPercent = promotions.ResultPercent
	PromoResultPrice   = promotions.ResultPrice

	PromoGiftPercent = promotions.GiftPercent
	PromoGiftAmount  = promotions.GiftAmount
	PromoGiftPrice   = promotions.GiftPrice

	PromoTypeBOGO        = promotions.TypeBOGO
	PromoTypeFixedAmount = promotions.TypeFixedAmount
	PromoTypePercent     = promotions.TypePercent

	PromoUnitPercent = promotions.DiscountUnitPercent
	PromoUnitAmount  = promotions.DiscountUnitAmount
)
