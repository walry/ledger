package ddd

import (
	"errors"
	"fmt"
	"strings"
)

// ErrInvalidStockCode 表示无法把输入归一化为一个确定的 A 股代码。
//
// 归一化失败必须报错而不是猜：猜错的代码会把两家公司拼进同一条指标序列，
// 而这种错误在数字上看不出来，只有人工核对报告列表才会发现。
var ErrInvalidStockCode = errors.New("ddd: invalid stock code")

// marketAliases 收拢常见数据源对市场的写法，统一映射到 SH / SZ / BJ。
var marketAliases = map[string]string{
	"SH": "SH", "SSE": "SH", "XSHG": "SH",
	"SZ": "SZ", "SZSE": "SZ", "XSHE": "SZ",
	"BJ": "BJ", "BSE": "BJ", "XBSE": "BJ",
}

// StockCode 是归一化后的 A 股代码：6 位数字 + 市场（SH / SZ / BJ）。
//
// 它是 report 与 investor 共用的值对象：报告落库时用它算 stock_key，
// 标的登记时用它做唯一键，两处必须遵守同一套归一化规则，否则同一条
// 序列会被拆成两个标的。零值表示「没有股票代码」，String() 返回空串。
type StockCode struct {
	code   string
	market string
}

// ParseStockCode 把各种写法归一化为 StockCode。
//
// 接受 600519 / 600519.SH / 600519.XSHG / sh600519 这几种写法；
// 明确写了市场后缀但与代码段冲突时（如 600519.SZ）直接报错，
// 因为此时「信代码段」和「信后缀」都是猜测，无法判断哪个是笔误。
func ParseStockCode(raw string) (StockCode, error) {
	s := strings.ToUpper(strings.TrimSpace(raw))
	if s == "" {
		return StockCode{}, fmt.Errorf("%w: empty", ErrInvalidStockCode)
	}

	var digits, market string
	if strings.Contains(s, ".") {
		parts := strings.Split(s, ".")
		if len(parts) != 2 {
			return StockCode{}, fmt.Errorf("%w: %q", ErrInvalidStockCode, raw)
		}
		normalized, ok := marketAliases[parts[1]]
		if !ok {
			return StockCode{}, fmt.Errorf("%w: unknown market suffix %q", ErrInvalidStockCode, parts[1])
		}
		digits, market = parts[0], normalized
	} else {
		// 前缀写法：sh600519 / sz000001 / bj430047
		for _, m := range []string{"SH", "SZ", "BJ"} {
			if strings.HasPrefix(s, m) && len(s) > len(m) {
				digits, market = s[len(m):], m
				break
			}
		}
		if digits == "" {
			digits = s
		}
	}

	if len(digits) != 6 || !allDigits(digits) {
		return StockCode{}, fmt.Errorf("%w: %q", ErrInvalidStockCode, raw)
	}

	derived, ok := marketOf(digits)
	if !ok {
		return StockCode{}, fmt.Errorf("%w: unsupported code segment %q", ErrInvalidStockCode, digits)
	}
	if market != "" && market != derived {
		return StockCode{}, fmt.Errorf("%w: %s is a %s code, not %s", ErrInvalidStockCode, digits, derived, market)
	}
	return StockCode{code: digits, market: derived}, nil
}

// marketOf 按代码段推断市场。
//
// 92 前缀必须在 9 前缀之前判断：北交所 920 代码段与沪市 B 股 900 同以 9 开头。
func marketOf(code string) (string, bool) {
	switch {
	case strings.HasPrefix(code, "92"):
		return "BJ", true
	case strings.HasPrefix(code, "6"), strings.HasPrefix(code, "9"):
		return "SH", true
	case strings.HasPrefix(code, "0"), strings.HasPrefix(code, "2"), strings.HasPrefix(code, "3"):
		return "SZ", true
	case strings.HasPrefix(code, "4"), strings.HasPrefix(code, "8"):
		return "BJ", true
	}
	return "", false
}

func allDigits(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// Code 返回 6 位数字部分。
func (c StockCode) Code() string { return c.code }

// Market 返回市场（SH / SZ / BJ）。
func (c StockCode) Market() string { return c.market }

// String 返回 600519.SH 形式的规范写法；零值返回空串。
func (c StockCode) String() string {
	if c.IsZero() {
		return ""
	}
	return c.code + "." + c.market
}

// IsZero 判断是否没有代码。
func (c StockCode) IsZero() bool { return c.code == "" }

// Equal 比较两个代码是否指向同一只股票。
func (c StockCode) Equal(other StockCode) bool { return c == other }
