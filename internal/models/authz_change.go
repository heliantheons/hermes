package models

import "time"

const (
	// AuthzKindPolicy 表示策略表变更。
	AuthzKindPolicy int16 = 1
	// AuthzKindRelationship 表示关系边表变更。
	AuthzKindRelationship int16 = 2

	// AuthzOpUpsert 表示新增或更新。
	AuthzOpUpsert int16 = 1
	// AuthzOpDelete 表示删除。
	AuthzOpDelete int16 = 2
)

// AuthzChange 短周期权限增量同步水位记录（不含审计字段）。
type AuthzChange struct {
	Seq        uint64    `gorm:"primaryKey;autoIncrement;column:seq" json:"seq"`
	ServiceID  string    `gorm:"column:service_id;not null" json:"service_id"`
	Kind       int16     `gorm:"column:kind;not null" json:"kind"`
	Op         int16     `gorm:"column:op;not null" json:"op"`
	IsSkeleton bool      `gorm:"column:is_skeleton;not null" json:"is_skeleton"`
	EntityKey  string    `gorm:"column:entity_key;not null" json:"entity_key"`
	CreatedAt  time.Time `gorm:"column:created_at;not null" json:"created_at"`
}

// TableName 返回同步水位表名。
func (AuthzChange) TableName() string { return "t_authz_change" }
