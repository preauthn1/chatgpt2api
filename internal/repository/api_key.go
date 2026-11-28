package repository

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"
)

type APIKey struct {
	ID         string    `gorm:"type:varchar(32);primaryKey"`
	Name       string    `gorm:"type:varchar(255);not null;uniqueIndex:api_key_role_name"`
	Role       string    `gorm:"type:varchar(16);not null;uniqueIndex:api_key_role_name"`
	KeyHash    string    `gorm:"type:varchar(128);uniqueIndex"`
	KeyPrefix  string    `gorm:"type:varchar(24)"`
	KeyLegacy  string    `gorm:"column:key;type:varchar(255)" json:"-"`
	Plan       string    `gorm:"type:varchar(32);not null;default:free"`
	Route      string    `gorm:"type:varchar(32);not null;default:web"`
	Enabled    bool      `gorm:"not null"`
	CreatedAt  time.Time `gorm:"not null"`
	LastUsedAt *time.Time
}

func (APIKey) TableName() string { return "api_keys" }

func (r *Repository) APIKeyByHash(ctx context.Context, hash string) (APIKey, error) {
	var item APIKey
	if err := r.db.WithContext(ctx).Where("key_hash = ? AND enabled = ?", hash, true).First(&item).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return APIKey{}, ErrNotFound
		}
		return APIKey{}, err
	}
	return item, nil
}

func (r *Repository) APIKeysEnabled(ctx context.Context) ([]APIKey, error) {
	var items []APIKey
	if err := r.db.WithContext(ctx).Where("enabled = ?", true).Find(&items).Error; err != nil {
		return nil, err
	}
	return items, nil
}

func (r *Repository) TouchAPIKey(ctx context.Context, id string, usedAt time.Time) error {
	return r.db.WithContext(ctx).Model(&APIKey{}).Where("id = ?", id).Update("last_used_at", usedAt).Error
}

func (r *Repository) APIKeys(ctx context.Context, role string) ([]APIKey, error) {
	var items []APIKey
	err := r.db.WithContext(ctx).Where("role = ?", role).Order("created_at").Find(&items).Error
	return items, err
}

func (r *Repository) APIKeyByID(ctx context.Context, id string) (APIKey, error) {
	var item APIKey
	if err := r.db.WithContext(ctx).Where("id = ?", id).First(&item).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return APIKey{}, ErrNotFound
		}
		return APIKey{}, err
	}
	return item, nil
}

func (r *Repository) APIKeyHashExists(ctx context.Context, hash string, excludeID string) (bool, error) {
	db := r.db.WithContext(ctx).Model(&APIKey{}).Where("key_hash = ?", hash)
	if excludeID != "" {
		db = db.Where("id <> ?", excludeID)
	}
	var count int64
	err := db.Count(&count).Error
	return count > 0, err
}

func (r *Repository) APIKeyNameExists(ctx context.Context, name string, role string, excludeID string) (bool, error) {
	db := r.db.WithContext(ctx).Model(&APIKey{}).Where("name = ? AND role = ?", name, role)
	if excludeID != "" {
		db = db.Where("id <> ?", excludeID)
	}
	var count int64
	err := db.Count(&count).Error
	return count > 0, err
}

func (r *Repository) SaveAPIKey(ctx context.Context, item APIKey) error {
	return r.db.WithContext(ctx).Save(&item).Error
}

func (r *Repository) DeleteAPIKey(ctx context.Context, id string) error {
	return r.db.WithContext(ctx).Delete(&APIKey{}, "id = ?", id).Error
}
