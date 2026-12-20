package models

import (
	"database/sql/driver"
	"fmt"
	"strings"
	"time"
)

// StringArray PostgreSQL TEXT[] 列的轻量编解码类型（无额外第三方驱动依赖）。
type StringArray []string

// Value 将字符串切片编码为 PostgreSQL 数组字面量。
func (a StringArray) Value() (driver.Value, error) {
	if len(a) == 0 {
		return "{}", nil
	}
	var b strings.Builder
	b.WriteByte('{')
	for i, s := range a {
		if i > 0 {
			b.WriteByte(',')
		}
		writePGArrayElem(&b, s)
	}
	b.WriteByte('}')
	return b.String(), nil
}

// Scan 从 PostgreSQL TEXT[] 返回值解析字符串切片。
func (a *StringArray) Scan(src any) error {
	if src == nil {
		*a = StringArray{}
		return nil
	}
	var raw string
	switch v := src.(type) {
	case string:
		raw = v
	case []byte:
		raw = string(v)
	case []string:
		out := make(StringArray, len(v))
		copy(out, v)
		*a = out
		return nil
	default:
		return fmt.Errorf("unsupported StringArray source type %T", src)
	}
	parsed, err := parsePGArray(raw)
	if err != nil {
		return err
	}
	*a = parsed
	return nil
}

// Policy 服务内预制常驻 Scope 策略包。
type Policy struct {
	ID          uint        `gorm:"primaryKey;autoIncrement;column:_id" json:"_id"`
	ServiceID   string      `gorm:"column:service_id;not null" json:"service_id"`
	PolicyID    string      `gorm:"column:policy_id;not null" json:"policy_id"`
	Name        string      `gorm:"column:name;not null" json:"name"`
	Description *string     `gorm:"column:description" json:"description,omitempty"`
	Scopes      StringArray `gorm:"column:scopes;type:text[];not null" json:"scopes"`
	CreatedAt   time.Time   `gorm:"column:created_at;not null" json:"created_at"`
	UpdatedAt   time.Time   `gorm:"column:updated_at;not null" json:"updated_at"`
}

// TableName 返回策略表名。
func (Policy) TableName() string { return "t_policy" }

// PrimaryKey 返回游标分页主键。
func (p Policy) PrimaryKey() uint { return p.ID }

func writePGArrayElem(b *strings.Builder, s string) {
	needsQuote := s == "" || strings.EqualFold(s, "null") || strings.ContainsAny(s, `{}," \t\n\r\\`)
	if !needsQuote {
		b.WriteString(s)
		return
	}
	b.WriteByte('"')
	for i := range len(s) {
		ch := s[i]
		if ch == '\\' || ch == '"' {
			b.WriteByte('\\')
		}
		b.WriteByte(ch)
	}
	b.WriteByte('"')
}

func parsePGArray(raw string) (StringArray, error) {
	if len(raw) < 2 || raw[0] != '{' || raw[len(raw)-1] != '}' {
		return nil, fmt.Errorf("invalid postgres array literal %q", raw)
	}
	inner := raw[1 : len(raw)-1]
	if inner == "" {
		return StringArray{}, nil
	}

	var out StringArray
	for i := 0; i < len(inner); {
		elem, next, err := readPGArrayElem(inner, i)
		if err != nil {
			return nil, err
		}
		out = append(out, elem)
		i = next
	}
	return out, nil
}

func readPGArrayElem(s string, start int) (string, int, error) {
	if s[start] == '"' {
		return readQuotedPGArrayElem(s, start)
	}
	elem, next := readUnquotedPGArrayElem(s, start)
	return elem, next, nil
}

func readQuotedPGArrayElem(s string, start int) (string, int, error) {
	var b strings.Builder
	for i := start + 1; i < len(s); i++ {
		ch := s[i]
		if ch == '\\' {
			if i+1 >= len(s) {
				return "", 0, fmt.Errorf("unterminated escape in postgres array")
			}
			b.WriteByte(s[i+1])
			i++
			continue
		}
		if ch == '"' {
			next, err := skipPGArrayComma(s, i+1)
			if err != nil {
				return "", 0, err
			}
			return b.String(), next, nil
		}
		b.WriteByte(ch)
	}
	return "", 0, fmt.Errorf("unterminated quoted element in postgres array")
}

func skipPGArrayComma(s string, pos int) (int, error) {
	if pos >= len(s) {
		return pos, nil
	}
	if s[pos] != ',' {
		return 0, fmt.Errorf("expected comma after quoted element at %d", pos)
	}
	return pos + 1, nil
}

func readUnquotedPGArrayElem(s string, start int) (string, int) {
	end := start
	for end < len(s) && s[end] != ',' {
		end++
	}
	elem := s[start:end]
	if end < len(s) && s[end] == ',' {
		end++
	}
	return elem, end
}
