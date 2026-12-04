package model

import (
	"context"
	"crypto/sha256"
	"fmt"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// ResponseID is the lowercase SHA-256 digest of the opaque upstream ID so
// identity is independent of database collation and upstream ID length.
type ResponseBinding struct {
	ResponseID     string `gorm:"primaryKey;size:64" json:"-"`
	UserID         int    `json:"user_id"`
	TokenID        int    `json:"token_id"`
	ChannelID      int    `json:"channel_id"`
	KeyFingerprint string `gorm:"size:64" json:"key_fingerprint"`
	CreatedAt      int64  `json:"created_at"`
	// ExpiresAt bounds cache residency. Durable ownership also applies after cache expiry.
	ExpiresAt int64 `json:"expires_at"`
}

func ResponseKeyFingerprint(key string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(key)))
}

// Save reserves the ID for its first owner and refreshes that owner's routing details.
func (binding *ResponseBinding) Save(ctx context.Context) (ResponseBinding, error) {
	var stored ResponseBinding
	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(binding).Error; err != nil {
			return err
		}
		if err := lockForUpdate(tx).Where("response_id = ?", binding.ResponseID).Take(&stored).Error; err != nil {
			return err
		}
		// Legacy cache entries can establish ownership but cannot replace a credential pin.
		if stored.UserID != binding.UserID || binding.KeyFingerprint == "" || stored == *binding {
			return nil
		}
		return tx.Model(&stored).Select("ChannelID", "KeyFingerprint", "TokenID", "ExpiresAt").Updates(binding).Error
	})
	if err != nil {
		return ResponseBinding{}, err
	}
	return stored, nil
}

func FindResponseBinding(ctx context.Context, id string) (ResponseBinding, bool, error) {
	var binding ResponseBinding
	result := DB.WithContext(ctx).Where("response_id = ?", id).Limit(1).Find(&binding)
	return binding, result.RowsAffected > 0, result.Error
}
