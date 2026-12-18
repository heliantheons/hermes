package models

import (
	"strings"
	"time"
)

// Relationship 服务内常驻关系图边（任意普通边=EdgeLink、@<policy_id>=EdgePolicy、*=EdgePass）。
type Relationship struct {
	ID        uint       `gorm:"primaryKey;autoIncrement;column:_id" json:"_id"`
	ServiceID string     `gorm:"column:service_id;not null" json:"service_id"`
	Entity    string     `gorm:"column:entity;not null" json:"entity"`
	Relation  string     `gorm:"column:relation;not null" json:"relation"`
	Target    string     `gorm:"column:target;not null" json:"target"`
	ExpiresAt *time.Time `gorm:"column:expires_at" json:"expires_at,omitempty"`
	CreatedAt time.Time  `gorm:"column:created_at;not null" json:"created_at"`
	UpdatedAt time.Time  `gorm:"column:updated_at;not null" json:"updated_at"`
}

// TableName 返回关系表名。
func (Relationship) TableName() string { return "t_relationship" }

// PrimaryKey 返回游标分页主键。
func (r Relationship) PrimaryKey() uint { return r.ID }

// FormatEntity 将旧五元组的 (type, id) 拼接为标准节点标识 "type:id"。
func FormatEntity(typ, id string) string {
	return typ + ":" + id
}

// SplitEntity 将标准节点标识 "type:id" 按首个 ':' 拆分为 (type, id)，供旧 proto/DTO 兼容层使用。
func SplitEntity(entity string) (typ, id string) {
	t, i, ok := strings.Cut(entity, ":")
	if !ok {
		return entity, ""
	}
	return t, i
}
