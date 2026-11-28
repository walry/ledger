package indicator

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/walry/ledger/internal/domain/coa"
)

// 表达式语法（刻意保持极小，可判定、可审计、无副作用）：
//
//	expr    = term (('+' | '-') term)*
//	term    = unary (('*' | '/') unary)*
//	unary   = '-' unary | primary
//	primary = number | ref | call | '(' expr ')'
//	call    = ident '(' [expr (',' expr)*] ')'
//	ref     = ident ('.' ident)*
//
// 不支持变量赋值、条件分支、循环、外部调用——财务公式不需要图灵完备，
// 需要的是「同一份输入永远得到同一个数」。
type node interface {
	writeTo(b *strings.Builder)
}

type numberNode struct{ value float64 }

type refNode struct{ name string }

type unaryNode struct {
	op byte
	x  node
}

type binaryNode struct {
	op   byte
	l, r node
}

type callNode struct {
	fn   string
	args []node
}

func (n numberNode) writeTo(b *strings.Builder) {
	b.WriteString(strconv.FormatFloat(n.value, 'g', -1, 64))
}
func (n refNode) writeTo(b *strings.Builder) { b.WriteString(n.name) }
func (n unaryNode) writeTo(b *strings.Builder) {
	b.WriteByte(n.op)
	n.x.writeTo(b)
}
func (n binaryNode) writeTo(b *strings.Builder) {
	b.WriteByte('(')
	n.l.writeTo(b)
	b.WriteByte(n.op)
	n.r.writeTo(b)
	b.WriteByte(')')
}
func (n callNode) writeTo(b *strings.Builder) {
	b.WriteString(n.fn)
	b.WriteByte('(')
	for i, arg := range n.args {
		if i > 0 {
			b.WriteByte(',')
		}
		arg.writeTo(b)
	}
	b.WriteByte(')')
}

// String 还原表达式文本，用于结果页展示「这个数是怎么算出来的」。
func String(n node) string {
	if n == nil {
		return ""
	}
	var b strings.Builder
	n.writeTo(&b)
	return b.String()
}

// functionArity 声明白名单函数及其参数个数（-1 表示可变参数）。
// 白名单之外的函数在解析期就会被拒绝，避免有人往公式里塞 I/O。
var functionArity = map[string]int{
	"avg":      1, // 期初期末平均；无期初时退化为期末
	"safe_div": 2, // 分母为 0 或空返回空
	"yoy":      1, // 同比，基期 <= 0 返回空
	"cagr":     2, // 复合增速，第二个参数为年数
	"coalesce": -1,
	"clamp":    3,
	"abs":      1,
	"min":      2,
	"max":      2,
	"round":    2,
}

type parser struct {
	src  []rune
	pos  int
	expr string
}

// Parse 解析表达式文本，返回可求值的 AST。
func Parse(src string) (node, error) {
	p := &parser{src: []rune(src), expr: src}
	p.skipSpace()
	n, err := p.parseExpr()
	if err != nil {
		return nil, err
	}
	p.skipSpace()
	if p.pos < len(p.src) {
		return nil, p.errf("unexpected %q", string(p.src[p.pos]))
	}
	return n, nil
}

func (p *parser) errf(format string, args ...any) error {
	return fmt.Errorf("expr %q at %d: %s", p.expr, p.pos, fmt.Sprintf(format, args...))
}

func (p *parser) skipSpace() {
	for p.pos < len(p.src) && (p.src[p.pos] == ' ' || p.src[p.pos] == '\t' || p.src[p.pos] == '\n') {
		p.pos++
	}
}

func (p *parser) peek() rune {
	if p.pos >= len(p.src) {
		return 0
	}
	return p.src[p.pos]
}

func (p *parser) parseExpr() (node, error) {
	left, err := p.parseTerm()
	if err != nil {
		return nil, err
	}
	for {
		p.skipSpace()
		op := p.peek()
		if op != '+' && op != '-' {
			return left, nil
		}
		p.pos++
		right, err := p.parseTerm()
		if err != nil {
			return nil, err
		}
		left = binaryNode{op: byte(op), l: left, r: right}
	}
}

func (p *parser) parseTerm() (node, error) {
	left, err := p.parseUnary()
	if err != nil {
		return nil, err
	}
	for {
		p.skipSpace()
		op := p.peek()
		if op != '*' && op != '/' {
			return left, nil
		}
		p.pos++
		right, err := p.parseUnary()
		if err != nil {
			return nil, err
		}
		left = binaryNode{op: byte(op), l: left, r: right}
	}
}

func (p *parser) parseUnary() (node, error) {
	p.skipSpace()
	if p.peek() == '-' {
		p.pos++
		x, err := p.parseUnary()
		if err != nil {
			return nil, err
		}
		return unaryNode{op: '-', x: x}, nil
	}
	return p.parsePrimary()
}

func (p *parser) parsePrimary() (node, error) {
	p.skipSpace()
	switch c := p.peek(); {
	case c == '(':
		p.pos++
		n, err := p.parseExpr()
		if err != nil {
			return nil, err
		}
		p.skipSpace()
		if p.peek() != ')' {
			return nil, p.errf("missing ')'")
		}
		p.pos++
		return n, nil
	case c >= '0' && c <= '9':
		start := p.pos
		for p.pos < len(p.src) && (isDigit(p.src[p.pos]) || p.src[p.pos] == '.') {
			p.pos++
		}
		value, err := strconv.ParseFloat(string(p.src[start:p.pos]), 64)
		if err != nil {
			return nil, p.errf("invalid number %q", string(p.src[start:p.pos]))
		}
		return numberNode{value: value}, nil
	case isIdentStart(c):
		name := p.readIdent()
		p.skipSpace()
		if p.peek() == '(' {
			return p.parseCall(name)
		}
		return refNode{name: name}, nil
	default:
		return nil, p.errf("unexpected %q", string(c))
	}
}

func (p *parser) parseCall(name string) (node, error) {
	arity, ok := functionArity[name]
	if !ok {
		return nil, p.errf("unknown function %q", name)
	}
	p.pos++ // '('
	call := callNode{fn: name}
	p.skipSpace()
	if p.peek() == ')' {
		p.pos++
	} else {
		for {
			arg, err := p.parseExpr()
			if err != nil {
				return nil, err
			}
			call.args = append(call.args, arg)
			p.skipSpace()
			switch p.peek() {
			case ',':
				p.pos++
				continue
			case ')':
				p.pos++
			default:
				return nil, p.errf("missing ')' in %s", name)
			}
			break
		}
	}
	if arity >= 0 && len(call.args) != arity {
		return nil, p.errf("%s expects %d arguments, got %d", name, arity, len(call.args))
	}
	if arity < 0 && len(call.args) == 0 {
		return nil, p.errf("%s expects at least 1 argument", name)
	}
	return call, nil
}

func (p *parser) readIdent() string {
	start := p.pos
	for p.pos < len(p.src) {
		c := p.src[p.pos]
		if isIdentStart(c) || isDigit(c) || c == '.' {
			p.pos++
			continue
		}
		break
	}
	return string(p.src[start:p.pos])
}

func isDigit(c rune) bool      { return c >= '0' && c <= '9' }
func isIdentStart(c rune) bool { return c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') }

// ---- 求值 ----

// Phase 表示取值口径：本期或期初（上期）。
type Phase int

const (
	// PhaseCurrent 本期数。
	PhaseCurrent Phase = iota
	// PhaseOpening 期初/上期数，用于平均余额与同比。
	PhaseOpening
)

// Source 为表达式提供科目取值。
type Source interface {
	// Value 返回科目在指定口径下的数值；未映射或未披露返回 nil。
	Value(code string, ph Phase) *float64
	// Has 返回该科目在当前报表中是否被识别（用于区分「未映射」与「值为空」）。
	Has(code string) bool
}

type evalEnv struct {
	source  Source
	resolve func(code string, env *evalEnv) *float64
	missing map[string]struct{}
	reason  string
	basis   string // avg 的口径：average / ending
	ops     []Operand
	opSeen  map[string]struct{}
}

// addMissing 记录求值过程中缺失的科目，供结果页提示「缺哪个科目算不出来」。
func (e *evalEnv) addMissing(code string) {
	if code != "" {
		e.missing[code] = struct{}{}
	}
}

// firstReason 保留首个失败原因，避免后段的 div_zero 覆盖更有信息量的 missing。
func (e *evalEnv) setReason(reason string) {
	if e.reason == "" {
		e.reason = reason
	}
}

// recordOperand 记录求值过程中引用到的标准科目及其取值，用于「计算过程」下钻。
// 同一个（科目, 期间）只记录一次，避免 avg 等函数把同一科目记两遍。
func (e *evalEnv) recordOperand(code, phase string, value *float64) {
	if e.opSeen == nil {
		e.opSeen = make(map[string]struct{}, 8)
	}
	key := code + "\x00" + phase
	if _, dup := e.opSeen[key]; dup {
		return
	}
	e.opSeen[key] = struct{}{}
	e.ops = append(e.ops, Operand{Code: code, Phase: phase, Value: value})
}

func phaseName(ph Phase) string {
	if ph == PhaseOpening {
		return "opening"
	}
	return "current"
}

func evalNode(n node, env *evalEnv, ph Phase) *float64 {
	switch v := n.(type) {
	case numberNode:
		out := v.value
		return &out

	case refNode:
		if coa.IsAccountCode(v.name) {
			value := env.source.Value(v.name, ph)
			if value == nil {
				env.addMissing(v.name)
				env.setReason(ReasonMissingAccount)
			} else {
				env.recordOperand(v.name, phaseName(ph), value)
			}
			return value
		}
		// 指标引用（如 CCC 引用 AR_DAYS）：不通期，直接取当期值
		if env.resolve == nil {
			env.setReason(ReasonUndefined)
			return nil
		}
		value := env.resolve(v.name, env)
		if value == nil {
			env.setReason(ReasonUndefined)
		}
		return value

	case unaryNode:
		x := evalNode(v.x, env, ph)
		if x == nil {
			return nil
		}
		out := -*x
		return &out

	case binaryNode:
		l := evalNode(v.l, env, ph)
		r := evalNode(v.r, env, ph)
		if l == nil || r == nil {
			return nil
		}
		return applyBinary(v.op, *l, *r, env)

	case callNode:
		return evalCall(v, env, ph)
	}
	env.setReason(ReasonUndefined)
	return nil
}

func applyBinary(op byte, l, r float64, env *evalEnv) *float64 {
	switch op {
	case '+':
		out := l + r
		return &out
	case '-':
		out := l - r
		return &out
	case '*':
		out := l * r
		return &out
	case '/':
		if r == 0 {
			env.setReason(ReasonDivZero)
			return nil
		}
		out := l / r
		return &out
	}
	env.setReason(ReasonUndefined)
	return nil
}

func evalCall(c callNode, env *evalEnv, ph Phase) *float64 {
	switch c.fn {
	case "avg":
		current := evalNode(c.args[0], env, PhaseCurrent)
		if current == nil {
			return nil
		}
		opening := evalNode(c.args[0], env, PhaseOpening)
		if opening == nil {
			// 期初缺失时退化为期末，并在结果上标注口径
			if env.basis == "" {
				env.basis = "ending"
			}
			return current
		}
		if env.basis == "" {
			env.basis = "average"
		}
		out := (*current + *opening) / 2
		return &out

	case "safe_div":
		l := evalNode(c.args[0], env, ph)
		r := evalNode(c.args[1], env, ph)
		if l == nil || r == nil {
			return nil
		}
		if *r == 0 {
			env.setReason(ReasonDivZero)
			return nil
		}
		out := *l / *r
		return &out

	case "yoy":
		current := evalNode(c.args[0], env, PhaseCurrent)
		prior := evalNode(c.args[0], env, PhaseOpening)
		if current == nil || prior == nil {
			if prior == nil {
				env.setReason(ReasonNoPrior)
			}
			return nil
		}
		if *prior <= 0 {
			// 负基数或零基数下同比增长率没有经济含义
			env.setReason(ReasonNegativeBase)
			return nil
		}
		out := (*current - *prior) / math.Abs(*prior)
		return &out

	case "cagr":
		years, ok := c.args[1].(numberNode)
		if !ok || years.value <= 0 {
			env.setReason(ReasonUndefined)
			return nil
		}
		// 复合增速需要 n 年历史数据；当前一份报告只带本期/上期两列，
		// 历史由 Source 提供，缺失时明确返回「历史不足」而不是用两期硬凑。
		if current := evalNode(c.args[0], env, PhaseCurrent); current == nil {
			return nil
		}
		env.setReason(ReasonInsufficientHistory)
		return nil

	case "coalesce":
		for _, arg := range c.args {
			if v := evalNode(arg, env, ph); v != nil {
				return v
			}
		}
		return nil

	case "clamp":
		x := evalNode(c.args[0], env, ph)
		lo := evalNode(c.args[1], env, ph)
		hi := evalNode(c.args[2], env, ph)
		if x == nil || lo == nil || hi == nil {
			return nil
		}
		out := math.Max(*lo, math.Min(*hi, *x))
		return &out

	case "abs":
		x := evalNode(c.args[0], env, ph)
		if x == nil {
			return nil
		}
		out := math.Abs(*x)
		return &out

	case "min", "max":
		l := evalNode(c.args[0], env, ph)
		r := evalNode(c.args[1], env, ph)
		if l == nil || r == nil {
			return nil
		}
		out := math.Min(*l, *r)
		if c.fn == "max" {
			out = math.Max(*l, *r)
		}
		return &out

	case "round":
		x := evalNode(c.args[0], env, ph)
		digits, ok := c.args[1].(numberNode)
		if x == nil || !ok {
			return nil
		}
		scale := math.Pow(10, digits.value)
		out := math.Round(*x*scale) / scale
		return &out
	}
	env.setReason(ReasonUndefined)
	return nil
}
