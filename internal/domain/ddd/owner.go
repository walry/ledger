package ddd

import (
	"context"
	"errors"
)

// OwnerID 是业务数据的归属用户标识（共享内核类型，避免领域上下文互相依赖）。
type OwnerID string

// NewOwnerID 构造归属标识。
func NewOwnerID(v string) OwnerID { return OwnerID(v) }

// String 返回字符串形式。
func (o OwnerID) String() string { return string(o) }

// IsZero 判断是否为空（空表示系统级数据，如内置工具）。
func (o OwnerID) IsZero() bool { return o == "" }

// ErrMissingOwner 表示上下文中缺少当前用户。
var ErrMissingOwner = errors.New("ddd: owner is required")

type ownerContextKey struct{}

// WithOwner 把归属用户写入上下文。
func WithOwner(ctx context.Context, id OwnerID) context.Context {
	if id.IsZero() {
		return ctx
	}
	return context.WithValue(ctx, ownerContextKey{}, id)
}

// OwnerFrom 读取上下文中的归属用户。
func OwnerFrom(ctx context.Context) (OwnerID, bool) {
	id, ok := ctx.Value(ownerContextKey{}).(OwnerID)
	return id, ok && !id.IsZero()
}

// RequireOwner 要求上下文必须携带归属用户。
func RequireOwner(ctx context.Context) (OwnerID, error) {
	id, ok := OwnerFrom(ctx)
	if !ok {
		return "", ErrMissingOwner
	}
	return id, nil
}
