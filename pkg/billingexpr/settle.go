package billingexpr

import (
	"fmt"

	"github.com/QuantumNous/new-api/common"
)

// quotaConversion converts raw expression output to quota based on the
// expression version. This is the central dispatch point for future versions
// that may use a different conversion formula.
func quotaConversion(exprOutput float64, snap *BillingSnapshot) float64 {
	if snap.TaskUsageBilling {
		return exprOutput * snap.QuotaPerUnit
	}
	switch snap.ExprVersion {
	default: // v1: coefficients are $/1M tokens prices
		return exprOutput / 1_000_000 * snap.QuotaPerUnit
	}
}

// EstimateRequestQuota prices the reservation using the channel's effective
// request. The same calculation applies when failover changes its tier policy.
func (snap *BillingSnapshot) EstimateRequestQuota(request RequestInput) error {
	params := TokenParams{
		P:   float64(snap.EstimatedPromptTokens),
		C:   float64(snap.EstimatedCompletionTokens),
		Len: float64(snap.EstimatedPromptTokens),
	}
	cost, trace, err := RunExprByHashWithRequest(snap.ExprString, snap.ExprHash, params, request)
	if err != nil {
		return err
	}
	before := quotaConversion(cost, snap)
	if trace.BillingUnit != BillingUnitRequest && snap.PreConsumeMultiplier != 0 {
		before *= snap.PreConsumeMultiplier
	}
	quota, err := QuotaRoundStrict(before * snap.GroupRatio)
	if err != nil {
		return err
	}
	snap.EstimatedQuotaBeforeGroup, snap.EstimatedQuotaAfterGroup = before, quota
	snap.EstimatedTier, snap.EstimatedBillingUnit = trace.MatchedTier, trace.BillingUnit
	snap.EstimatedFixedPrice, snap.EstimatedImageCount = trace.FixedPrice, trace.ImageCount
	return nil
}

// ComputeTieredQuota runs the Expr from a frozen BillingSnapshot against
// actual token counts and returns the settlement result.
func ComputeTieredQuota(snap *BillingSnapshot, params TokenParams) (TieredResult, error) {
	return ComputeTieredQuotaWithRequest(snap, params, RequestInput{})
}

func ComputeTieredQuotaWithRequest(snap *BillingSnapshot, params TokenParams, request RequestInput) (TieredResult, error) {
	if snap.TaskUsageBilling && UsesFixedPricingByHash(snap.ExprString, snap.ExprHash) {
		return TieredResult{}, fmt.Errorf("fixed pricing is not supported for task usage expressions")
	}
	cost, trace, err := RunExprByHashWithRequest(snap.ExprString, snap.ExprHash, params, request)
	if err != nil {
		return TieredResult{}, err
	}

	quotaBeforeGroup := quotaConversion(cost, snap)
	afterGroup, clamp := common.QuotaRoundChecked(quotaBeforeGroup * snap.GroupRatio)
	crossed := trace.MatchedTier != snap.EstimatedTier

	result := TieredResult{
		ImageCount:             trace.ImageCount,
		BillingUnit:            trace.BillingUnit,
		FixedPrice:             trace.FixedPrice,
		ActualQuotaBeforeGroup: quotaBeforeGroup,
		ActualQuotaAfterGroup:  afterGroup,
		MatchedTier:            trace.MatchedTier,
		RequestRules:           trace.RequestRules,
		CrossedTier:            crossed,
		Clamp:                  clamp,
	}
	if trace.BillingUnit == BillingUnitToken && UsedVarsByHash(snap.ExprString, snap.ExprHash)["img_cr"] {
		result.BillingTokens = &params
	}
	return result, nil
}
