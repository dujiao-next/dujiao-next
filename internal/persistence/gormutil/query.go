package gormutil

import (
	"fmt"
	"strings"

	"github.com/dujiao-next/internal/constants"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var localizedJSONSearchKeys = append([]string(nil), constants.SupportedLocales...)

func DialectName(db *gorm.DB) string {
	if db == nil || db.Dialector == nil {
		return "sqlite"
	}
	name := strings.ToLower(strings.TrimSpace(db.Dialector.Name()))
	if name == "" {
		return "sqlite"
	}
	return name
}

func JSONTextExpr(db *gorm.DB, column, key string) string {
	return JSONTextExprByDialect(DialectName(db), column, key)
}

func JSONTextExprByDialect(dialect, column, key string) string {
	switch strings.ToLower(strings.TrimSpace(dialect)) {
	case "postgres", "postgresql":
		return fmt.Sprintf("(%s::jsonb ->> '%s')", column, key)
	default:
		return fmt.Sprintf("json_extract(%s, '$.\"%s\"')", column, key)
	}
}

func JSONArrayLengthExpr(db *gorm.DB, column string) string {
	return JSONArrayLengthExprByDialect(DialectName(db), column)
}

func JSONArrayLengthExprByDialect(dialect, column string) string {
	switch strings.ToLower(strings.TrimSpace(dialect)) {
	case "postgres", "postgresql":
		return fmt.Sprintf("jsonb_array_length(COALESCE(%s::jsonb, '[]'::jsonb))", column)
	default:
		return fmt.Sprintf("json_array_length(COALESCE(%s, '[]'))", column)
	}
}

// BuildLocalizedLikeCondition 构建普通列和多语言 JSON 列的模糊查询条件。
func BuildLocalizedLikeCondition(db *gorm.DB, plainColumns, jsonColumns []string) (string, int) {
	return BuildLocalizedLikeConditionByDialect(DialectName(db), plainColumns, jsonColumns)
}

func BuildLocalizedLikeConditionByDialect(dialect string, plainColumns, jsonColumns []string) (string, int) {
	parts := make([]string, 0, len(plainColumns)+len(jsonColumns)*len(localizedJSONSearchKeys))
	argCount := 0
	operator := "LIKE"
	if normalized := strings.ToLower(strings.TrimSpace(dialect)); normalized == "postgres" || normalized == "postgresql" {
		operator = "ILIKE"
	}

	for _, column := range plainColumns {
		trimmed := strings.TrimSpace(column)
		if trimmed == "" {
			continue
		}
		parts = append(parts, fmt.Sprintf("%s %s ?", trimmed, operator))
		argCount++
	}

	for _, column := range jsonColumns {
		trimmed := strings.TrimSpace(column)
		if trimmed == "" {
			continue
		}
		for _, key := range localizedJSONSearchKeys {
			parts = append(parts, fmt.Sprintf("%s %s ?", JSONTextExprByDialect(dialect, trimmed, key), operator))
			argCount++
		}
	}

	return strings.Join(parts, " OR "), argCount
}

func RepeatLikeArgs(like string, count int) []interface{} {
	args := make([]interface{}, 0, count)
	for i := 0; i < count; i++ {
		args = append(args, like)
	}
	return args
}

func ApplyPagination(query *gorm.DB, page, pageSize int) *gorm.DB {
	if query == nil || pageSize <= 0 {
		return query
	}
	if page < 1 {
		page = 1
	}
	offset := (page - 1) * pageSize
	if offset < 0 {
		offset = 0
	}
	return query.Limit(pageSize).Offset(offset)
}

// LockActiveIDs 在事务中锁住仍存在的业务行。只接受仓储指定的固定表名。
// PostgreSQL 的共享锁与永久删除的 FOR UPDATE 互斥，SQLite 使用同一写事务。
func LockActiveIDs(tx *gorm.DB, table string, ids []uint) ([]uint, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	var found []uint
	err := tx.Table(table).Clauses(clause.Locking{Strength: "SHARE"}).
		Where("id IN ? AND deleted_at IS NULL", ids).Order("id").Pluck("id", &found).Error
	return found, err
}

// CreateWithParent 用于在支付、对接或通知完成后异步写入的记录。
// 避免读取业务快照之后、写入之前主记录被永久删除，或通过关联自动保存重新创建主记录。
func CreateWithParent(db *gorm.DB, table string, id uint, row any) error {
	return db.Transaction(func(tx *gorm.DB) error {
		found, err := LockActiveIDs(tx, table, []uint{id})
		if err != nil {
			return err
		}
		if len(found) == 0 {
			return gorm.ErrRecordNotFound
		}
		return tx.Omit(clause.Associations).Create(row).Error
	})
}
